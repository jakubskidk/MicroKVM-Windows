# Connect two computers

Plug the keyboard and mouse into the Controller. Connect both PCs to separate inputs on the shared monitor. Enable DDC/CI in the monitor menu and keep its physical input buttons accessible. [Connection diagram](README.md#how-it-works)

The screenshots below are previews from the native Windows UI with example addresses and a demonstration QR. Use your own addresses and scan the QR shown by your Receiver during setup.

Download the Windows x64 MicroKVM ZIP from **Assets** and extract it on both PCs. Use a standard Windows account on each PC. [GitHub releases](https://github.com/jakubskidk/MicroKVM-Windows/releases)

## 1. Choose a role

Extract the same Windows x64 ZIP on both PCs and open `MicroKVM.exe`. Select **Controller (Sender)** on the computer with the keyboard and mouse. Select **Receiver** on the other computer.

![Step 1 showing the Controller and Receiver role selector](docs/screenshots/01-role.png)

## 2. Choose your network

On each computer, select its LAN adapter and enter the other computer’s IPv4 address. On the Controller, enter the monitor input code for each PC. DisplayPort 1 and HDMI 1 often use **15** and **17**. Use **Input code help → Read current input** to check what your monitor reports. [Find the monitor input codes](#find-the-monitor-input-codes)

![Step 2 with example LAN addresses, monitor input values 15 and 17, and the input code help button](docs/screenshots/02-network.png)

## 3. Pair the devices

1. On the **Receiver**, select **Show pattern**. Read the six blocks left to right, then top to bottom.

   ![Receiver showing six highlighted blocks in order](docs/screenshots/03-receiver.png)

2. On the **Controller**, select the same six named blocks in order and click **Pair device**.

   ![Controller showing the twelve available blocks and the Pair device button](docs/screenshots/03-controller.png)

3. Back on the **Receiver**, click **Approve device**.

   ![Receiver showing the Controller address and the Approve device button](docs/screenshots/03-approve.png)

The pattern lasts two minutes and allows one attempt. After verification you have 90 seconds to approve the device. If you share a single screen during setup, use the monitor’s physical input menu to view each computer.

## 4. Scan the QR on the Receiver

Scan the Receiver’s QR with your Authenticator. Check the entry name below the code and select **I scanned the QR** on the Receiver.

![Step 4 on the Receiver with demonstration QR and the I scanned the QR button](docs/screenshots/04-authenticator.png)

## 5. Enter the code on the Controller

The Receiver should show that it is awaiting a code. If it is disconnected, select **Start listening** there. On the **Controller**, enter the six-digit code shown in the Authenticator and select **Connect**. The first successful code completes enrollment.

![Step 5 on the Controller showing the six-digit code field and Connect button](docs/screenshots/05-connect.png)

## 6. Switch computers

When both PCs show **Connected**, select the Controller’s physical input on the monitor if needed. Press **F12 on the Controller keyboard** to switch the display, keyboard and mouse to the Receiver. Press **F12** again to return.

![Controller showing Connected and telling you to press F12 to switch to the Receiver](docs/screenshots/06-ready.png)

![Receiver confirming the connection and telling you where to press F12](docs/screenshots/06-receiver-ready.png)

Use **Ctrl+Alt+F12** or **Disconnect** to end the session. The Receiver’s own keyboard can also end it. If the display stays on the Receiver, select the Controller’s source in the monitor’s input menu.

## Widget and tray

The main window shows a text status. The widget uses an icon and color. A green checkmark means connected, green signal bars mean remote control is active on the Receiver, an amber lock means awaiting a code, a red warning means disconnected or blocked, and a gray mouse means idle.

- Select **Widget** for a 156 × 40 logical-pixel strip. Drag its background to move it. Hover over an icon to see its label. The house opens the main window and the square disconnects the session.
- Select **Minimize to tray** in the main window or use the widget’s minus icon. MicroKVM moves to the notification area by the Windows clock. The icon may be in the overflow area.
- Click the tray icon to open MicroKVM or right-click for the menu. During active remote control on the Receiver, MicroKVM keeps a visible indicator and offers **Disconnect**.

![Always-on-top widget with a connection checkmark, house, stop square and minus icon](docs/screenshots/widget.png)

## If setup stalls

- **The Receiver shows Approve device, but setup goes back a step.** Check the pairing message on both PCs, confirm both run the same version and start with a fresh pattern if the approval timed out.
- **The Controller rejects the six-digit code.** Use the current code from the entry named under the Receiver’s QR. Check that the Receiver and phone clocks are correct.
- **The Receiver reports a storage failure.** Windows was unable to save the authentication state. Check the Receiver’s message before retrying.
- **The network changed.** Confirm the configured LAN is still available and approved, then reconnect with a fresh code. If the IP addresses changed, reset pairing and run setup again.

## Reconnect after sleep

1. Wake and unlock the **Receiver**. If it was listening before sleep, it resumes listening automatically. If Windows has not restored the selected LAN, use **Start listening** once the network is ready.
2. On the **Controller**, select **Connect**. Enter a fresh Authenticator code if requested. Your saved pairing remains in place. Press **F12** to switch control after connecting.

On the Receiver, enable **Menu → Start Receiver at Windows sign-in** to start MicroKVM in the tray when that account signs in. After a full sign-out, the Receiver starts listening when you sign back in. The lock and sign-in screens cannot be controlled.

On a trusted pair, enable **Menu → Allow Connect without a new code for 12 hours** on the Receiver. Leave the code field blank when reconnecting. The window starts with the most recent accepted Authenticator code and does not extend when you reconnect.

## Choose a monitor input

Tap **F12** to switch between the two paired computers. Hold **F12** to open the input picker. If the Receiver or input 3 is showing, the picker first returns the display to the Controller so you can see the choices. A brief indicator appears on the Controller or Receiver when you switch.

To add input 3, disconnect and open **Menu → Configure third monitor input** on the Controller. Enter a distinct decimal DDC/CI code. The third input changes only the picture. Tap **F12** to return, or use the monitor buttons if DDC/CI cannot reach the monitor from either paired computer.

## Find the monitor input codes

1. Enable DDC/CI in the monitor’s own menu. Find the input names by the sockets or in the monitor’s input menu.
2. Select the Controller’s source using the monitor buttons. On the Controller open **Input code help**, select **Read current input** and record the decimal value next to the shared monitor’s name.
3. Select the Receiver’s source using the monitor buttons. Open **Input code help** on the Receiver and record its decimal value. Enter both values on the Controller.

Common DDC/CI values are DP 1 = **15**, DP 2 = **16**, HDMI 1 = **17** and HDMI 2 = **18**. Some models use different values. When the read is unavailable, check the monitor model’s manual for **Input Source (VCP 0x60)**. If a manual lists hexadecimal values, use Programmer mode in Windows Calculator to read the decimal equivalent. For example, 0x11 is 17.

**Read current input** queries the active input reported by each reachable display. Passive reporting can differ by model or adapter. Keep the monitor’s physical controls accessible.
