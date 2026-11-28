package main

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"syscall"
	"unsafe"
)

var iphelp = systemDLL("iphlpapi.dll")
var readInterface = iphelp.NewProc("GetIpInterfaceEntry")

// Prefix of MIB_IPINTERFACE_ROW and storage for the remaining x64 fields.
type ipInterfaceRow struct {
	family                             uint16
	luid                               uint64
	index, maxReassembly               uint32
	identifier                         uint64
	minAdvertisement, maxAdvertisement uint32
	advertising, forwarding            byte
	weakSend, weakReceive              byte
	remaining                          [124]byte
}

func strongHostReceive() bool {
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		row := ipInterfaceRow{family: syscall.AF_INET, index: uint32(iface.Index)}
		status, _, _ := readInterface.Call(uintptr(unsafe.Pointer(&row)))
		if status == 1168 || status == 2 { // Interface has no IPv4 row.
			continue
		}
		if status != 0 || row.weakReceive != 0 {
			return false
		}
	}
	return true
}

type lanChoice struct {
	ip, name string
	index    int
}

func lanChoices() []lanChoice {
	var out []lanChoice
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) == 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if subnet, ok := a.(*net.IPNet); ok && private4(subnet.IP) {
				out = append(out, lanChoice{subnet.IP.String(), iface.Name, iface.Index})
			}
		}
	}
	return out
}
func (c configuration) checkRoute() error {
	local, peer := net.ParseIP(c.Local).To4(), net.ParseIP(c.Peer).To4()
	if !private4(local) || !private4(peer) || local.Equal(peer) {
		return errors.New("Choose two different LAN addresses")
	}
	iface, err := net.InterfaceByIndex(c.Interface)
	if err != nil || iface.Name != c.InterfaceName || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) == 0 {
		return errors.New("The selected LAN interface is unavailable")
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return err
	}
	found := false
	for _, a := range addrs {
		if subnet, ok := a.(*net.IPNet); ok && subnet.IP.Equal(local) && subnet.Contains(peer) {
			found = true
			break
		}
	}
	if !found {
		return errors.New("The peer is outside the selected LAN subnet")
	}
	// Check the unrestricted preferred route first. We never force a route if Windows prefers another interface.
	var row [14]uint32
	result, _, _ := iphelp.NewProc("GetBestRoute").Call(uintptr(binary.LittleEndian.Uint32(peer)), 0, uintptr(unsafe.Pointer(&row[0])))
	if result != 0 || row[1] == 0 || row[3] != 0 || int(row[4]) != c.Interface {
		return errors.New("Windows does not report a direct route on the selected LAN")
	}
	if !strongHostReceive() {
		return errors.New("Windows does not report strong-host IPv4 reception")
	}
	return nil
}

func (c configuration) matches(conn net.Conn) bool {
	local, okLocal := conn.LocalAddr().(*net.TCPAddr)
	peer, okPeer := conn.RemoteAddr().(*net.TCPAddr)
	return okLocal && okPeer && local.IP.Equal(net.ParseIP(c.Local)) && peer.IP.Equal(net.ParseIP(c.Peer)) && c.checkRoute() == nil
}

func (c configuration) configuredPeer(conn net.Conn) bool {
	peer, ok := conn.RemoteAddr().(*net.TCPAddr)
	return ok && peer.IP.Equal(net.ParseIP(c.Peer))
}

func (c configuration) dial(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(c.Local)}, Control: c.socketControl}
	return d.DialContext(ctx, "tcp4", net.JoinHostPort(c.Peer, port))
}
func (c configuration) listen(ctx context.Context) (net.Listener, error) {
	lc := net.ListenConfig{Control: c.socketControl}
	return lc.Listen(ctx, "tcp4", net.JoinHostPort(c.Local, port))
}
func (c configuration) socketControl(_, _ string, raw syscall.RawConn) error {
	var optErr error
	err := raw.Control(func(fd uintptr) {
		// Winsock expects the outgoing IPv4 interface index in network byte order.
		var index [4]byte
		binary.BigEndian.PutUint32(index[:], uint32(c.Interface))
		optErr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_IP, 31, int(binary.LittleEndian.Uint32(index[:])))
	})
	if err != nil {
		return err
	}
	return optErr
}
