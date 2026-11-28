package main

import (
	"embed"
	"image"
	"image/color"
	"image/png"
	"syscall"
	"unsafe"
)

//go:embed assets/kenney/*.png
var iconFiles embed.FS

var glyphCache = make(map[string]*image.Alpha)

func rgb(v uintptr) uintptr { return (v>>16)&255 | v&0xff00 | (v&255)<<16 }

func glyph(name string) *image.Alpha {
	if mask, ok := glyphCache[name]; ok {
		return mask
	}
	f, err := iconFiles.Open("assets/kenney/" + name + ".png")
	if err != nil {
		return nil
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		return nil
	}
	bounds := im.Bounds()
	tight := image.Rectangle{Min: bounds.Max, Max: bounds.Min}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if _, _, _, a := im.At(x, y).RGBA(); a != 0 {
				tight.Min.X = min(tight.Min.X, x)
				tight.Min.Y = min(tight.Min.Y, y)
				tight.Max.X = max(tight.Max.X, x+1)
				tight.Max.Y = max(tight.Max.Y, y+1)
			}
		}
	}
	if tight.Empty() {
		return nil
	}
	mask := image.NewAlpha(tight)
	for y := tight.Min.Y; y < tight.Max.Y; y++ {
		for x := tight.Min.X; x < tight.Max.X; x++ {
			_, _, _, a := im.At(x, y).RGBA()
			mask.SetAlpha(x, y, color.Alpha{A: uint8(a >> 8)})
		}
	}
	glyphCache[name] = mask
	return mask
}

type dibHeader struct {
	size                   uint32
	width, height          int32
	planes, bits           uint16
	compression, imageSize uint32
	xppm, yppm             int32
	colors, important      uint32
}

func glyphBitmap(name string, size int, fg, bg uintptr, tile bool) uintptr {
	mask := glyph(name)
	if mask == nil || size < 1 || size > 256 {
		return 0
	}
	spec := dibHeader{size: 40, width: int32(size), height: -int32(size), planes: 1, bits: 32}
	var bits *uint32
	bitmap := invoke(gdi, "CreateDIBSection", 0, uintptr(unsafe.Pointer(&spec)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		return 0
	}
	dest := unsafe.Slice(bits, size*size)
	if tile {
		radius := max(1, size/4)
		for y := range size {
			for x := range size {
				dx := max(radius-x, x-(size-radius-1), 0)
				dy := max(radius-y, y-(size-radius-1), 0)
				if dx*dx+dy*dy <= radius*radius {
					dest[y*size+x] = iconPixel(bg, 255)
				}
			}
		}
	}
	b := mask.Bounds()
	limit := size - 2
	if tile {
		limit = size * 5 / 8
	}
	limit = max(limit, 1)
	width := max(1, b.Dx()*limit/max(b.Dx(), b.Dy()))
	height := max(1, b.Dy()*limit/max(b.Dx(), b.Dy()))
	left, top := (size-width)/2, (size-height)/2
	for y := range height {
		y0 := y * b.Dy() / height
		y1 := max(y0+1, (y+1)*b.Dy()/height)
		for x := range width {
			x0 := x * b.Dx() / width
			x1 := max(x0+1, (x+1)*b.Dx()/width)
			var sum uint32
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					sum += uint32(mask.AlphaAt(b.Min.X+xx, b.Min.Y+yy).A)
				}
			}
			a := sum / uint32((x1-x0)*(y1-y0))
			d := (top+y)*size + left + x
			if tile && dest[d] != 0 {
				blended := uintptr(0)
				for _, shift := range []uint{0, 8, 16} {
					blended |= uintptr((uint32(fg>>shift&255)*a+uint32(bg>>shift&255)*(255-a))/255) << shift
				}
				dest[d] = iconPixel(blended, 255)
			} else {
				dest[d] = iconPixel(fg, a)
			}
		}
	}
	return bitmap
}

func iconPixel(c uintptr, a uint32) uint32 {
	r, g, b := uint32(c&255)*a/255, uint32(c>>8&255)*a/255, uint32(c>>16&255)*a/255
	return a<<24 | r<<16 | g<<8 | b
}

type iconStyle struct {
	name   string
	size   int
	fg, bg uintptr
	tile   bool
}

func (w *window) iconFor(style iconStyle) uintptr {
	if h, ok := w.icons[style]; ok {
		return h
	}
	bitmap := glyphBitmap(style.name, style.size, style.fg, style.bg, style.tile)
	if bitmap == 0 {
		return 0
	}
	defer invoke(gdi, "DeleteObject", bitmap)
	stride := ((style.size + 15) / 16) * 2
	zero := make([]byte, stride*style.size)
	mask := invoke(gdi, "CreateBitmap", uintptr(style.size), uintptr(style.size), 1, 1, uintptr(unsafe.Pointer(&zero[0])))
	if mask == 0 {
		return 0
	}
	defer invoke(gdi, "DeleteObject", mask)
	info := struct {
		icon, x, y  uint32
		mask, color uintptr
	}{1, 0, 0, mask, bitmap}
	h := invoke(user32, "CreateIconIndirect", uintptr(unsafe.Pointer(&info)))
	if h != 0 {
		if w.icons == nil {
			w.icons = make(map[iconStyle]uintptr)
		}
		w.icons[style] = h
	}
	return h
}

type palette struct {
	backdrop, panel, ink, muted, border uintptr
	button, selected, accent, onAccent  uintptr
	success, waiting, failed            uintptr
}

func colors(contrast bool) palette {
	if contrast {
		window, text := invoke(user32, "GetSysColor", 5), invoke(user32, "GetSysColor", 8)
		button, focus := invoke(user32, "GetSysColor", 15), invoke(user32, "GetSysColor", 13)
		return palette{window, window, text, text, text, button, focus, focus, invoke(user32, "GetSysColor", 14), text, text, text}
	}
	return palette{
		backdrop: rgb(0x202124), panel: rgb(0x202124), ink: rgb(0xF3F4F6), muted: rgb(0xBEC2C9), border: rgb(0x42454C),
		button: rgb(0x2D3035), selected: rgb(0x3A495D), accent: rgb(0x90BEF5), onAccent: rgb(0x112844),
		success: rgb(0x9DDBC0), waiting: rgb(0xFFD188), failed: rgb(0xFFB4AE),
	}
}

func setWindowChrome(hwnd uintptr, p palette, contrast bool) {
	mode := uint32(1)
	caption, text, border := uint32(p.backdrop), uint32(p.ink), uint32(p.border)
	if contrast {
		mode = 0
		caption, text, border = ^uint32(0), ^uint32(0), ^uint32(0)
	}
	for _, attribute := range []struct {
		id    uintptr
		value uint32
	}{
		{20, mode}, {33, 2}, {34, border}, {35, caption}, {36, text},
	} {
		invoke(dwm, "DwmSetWindowAttribute", hwnd, attribute.id, uintptr(unsafe.Pointer(&attribute.value)), 4)
	}
}

func (w *window) box(dc uintptr, r *rect, fill, border uintptr, radius int) {
	brush := invoke(gdi, "CreateSolidBrush", fill)
	pen := invoke(gdi, "CreatePen", 0, 1, border)
	if brush != 0 && pen != 0 {
		oldBrush := invoke(gdi, "SelectObject", dc, brush)
		oldPen := invoke(gdi, "SelectObject", dc, pen)
		invoke(gdi, "RoundRect", dc, uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom), w.scale(radius), w.scale(radius))
		invoke(gdi, "SelectObject", dc, oldPen)
		invoke(gdi, "SelectObject", dc, oldBrush)
	}
	if pen != 0 {
		invoke(gdi, "DeleteObject", pen)
	}
	if brush != 0 {
		invoke(gdi, "DeleteObject", brush)
	}
}

func (w *window) showGlyph(dc uintptr, name string, x, y int32, size int, fg, bg uintptr, tile bool) {
	if icon := w.iconFor(iconStyle{name, size, fg, bg, tile}); icon != 0 {
		invoke(user32, "DrawIconEx", dc, uintptr(x), uintptr(y), icon, uintptr(size), uintptr(size), 0, 0, 3)
	}
}

type drawItem struct {
	controlType, id, item, action, state uint32
	hwnd, dc                             uintptr
	bounds                               rect
	itemData                             uintptr
}

func (w *window) drawButton(item *drawItem, font uintptr, scale func(int) uintptr) {
	p := w.palette
	fill, ink := p.button, p.ink
	if item.id == idProceed || item.id == idReadInput {
		fill, ink = p.accent, p.onAccent
	}
	if item.id == idDisconnect {
		ink = p.failed
	}
	if item.state&1 != 0 {
		fill, ink = p.selected, p.ink
	}
	if item.state&1 != 0 && w.contrast {
		ink = p.onAccent
	}
	if item.state&4 != 0 {
		fill, ink = p.panel, p.muted
	}
	background := w.panelBrush
	invoke(user32, "FillRect", item.dc, uintptr(unsafe.Pointer(&item.bounds)), background)
	border := fill
	if w.contrast {
		border = p.border
	}
	w.box(item.dc, &item.bounds, fill, border, 6)
	text := syscall.StringToUTF16(readText(item.hwnd))
	length := uintptr(len(text) - 1)
	textBounds := item.bounds
	old := invoke(gdi, "SelectObject", item.dc, font)
	flags := uintptr(0x8825)
	name := buttonGlyph(uintptr(item.id))
	if w.widget && (item.id == idOpenMain || item.id == idDisconnect || item.id == idHideTray) {
		size := int32(scale(17))
		x := (item.bounds.left + item.bounds.right - size) / 2
		y := (item.bounds.top + item.bounds.bottom - size) / 2
		w.showGlyph(item.dc, name, x, y, int(size), ink, 0, false)
		length = 0
		name = ""
	}
	if name != "" {
		var measured point
		invoke(gdi, "GetTextExtentPoint32W", item.dc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&measured)))
		units, gap, pad := int32(scale(14)), int32(scale(10)), int32(scale(6))
		group := units + gap + measured.X
		left := item.bounds.left + max(pad, (item.bounds.right-item.bounds.left-group)/2)
		top := (item.bounds.top + item.bounds.bottom - units) / 2
		w.showGlyph(item.dc, name, left, top, int(units), ink, 0, false)
		textBounds.left, textBounds.right = left+units+gap, textBounds.right-pad
		flags &^= 1
	}
	invoke(gdi, "SetBkMode", item.dc, 1)
	invoke(gdi, "SetTextColor", item.dc, ink)
	if length != 0 {
		invoke(user32, "DrawTextW", item.dc, uintptr(unsafe.Pointer(&text[0])), length, uintptr(unsafe.Pointer(&textBounds)), flags)
	}
	invoke(gdi, "SelectObject", item.dc, old)
	if item.state&0x10 != 0 && item.state&0x200 == 0 {
		inset := int32(scale(3))
		focus := rect{item.bounds.left + inset, item.bounds.top + inset, item.bounds.right - inset, item.bounds.bottom - inset}
		invoke(user32, "DrawFocusRect", item.dc, uintptr(unsafe.Pointer(&focus)))
	}
}

type measureItem struct {
	controlType, id, item, width, height uint32
	itemData                             uintptr
}

func (w *window) drawComboItem(item *drawItem) {
	p := w.palette
	fill, ink := p.button, p.ink
	if item.state&1 != 0 && item.state&0x1000 == 0 {
		fill, ink = p.accent, p.onAccent
	}
	brush := invoke(gdi, "CreateSolidBrush", fill)
	invoke(user32, "FillRect", item.dc, uintptr(unsafe.Pointer(&item.bounds)), brush)
	invoke(gdi, "DeleteObject", brush)
	if item.item == ^uint32(0) {
		return
	}
	size := invoke(user32, "SendMessageW", item.hwnd, 0x149, uintptr(item.item), 0)
	if size > 1024 {
		return
	}
	name := make([]uint16, size+1)
	invoke(user32, "SendMessageW", item.hwnd, 0x148, uintptr(item.item), uintptr(unsafe.Pointer(&name[0])))
	bounds := item.bounds
	bounds.left += int32(w.scale(9))
	old := invoke(gdi, "SelectObject", item.dc, w.font)
	invoke(gdi, "SetBkMode", item.dc, 1)
	invoke(gdi, "SetTextColor", item.dc, ink)
	invoke(user32, "DrawTextW", item.dc, uintptr(unsafe.Pointer(&name[0])), size, uintptr(unsafe.Pointer(&bounds)), 0x8824)
	invoke(gdi, "SelectObject", item.dc, old)
	if item.state&0x10 != 0 && item.state&0x200 == 0 {
		invoke(user32, "DrawFocusRect", item.dc, uintptr(unsafe.Pointer(&item.bounds)))
	}
}

func buttonGlyph(id uintptr) string {
	switch id {
	case idOpenMain:
		return "home"
	case idProceed:
		return "next"
	case idMenu:
		return "menuGrid"
	case idMonitorHelp:
		return "information"
	case idWidget:
		return "larger"
	case idHideTray:
		return "minus"
	case idDisconnect:
		return "stop"
	case idExit:
		return "exitRight"
	}
	return ""
}
