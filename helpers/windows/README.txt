TABLET MONITOR FOR WINDOWS  (Windows 10 or 11, 64-bit)
Use your Lenovo tablet as an extra screen with touch control.

INSTALL
  Run TabletMonitor-Setup.exe and click Yes. It goes into your user folder
  (no admin needed) and adds "Tablet Monitor" to the Start menu and desktop.
  If Windows says "Windows protected your PC": click "More info" > "Run anyway"
  (the app isn't signed with a paid certificate).
  Portable instead: unzip TabletMonitor-Windows.zip and run TabletMonitor.exe.

FIRST TIME
1. Open the "Tablet Monitor" app on the tablet.
2. Open Tablet Monitor on the computer and click Start.
3. Windows asks "Do you want to allow this app to make changes?" - click Yes.
   (If it asks to install device software from "SignPath Foundation",
   click Install.) This adds the extra screen - only the first time.
4. The tablet shows a 6-digit code. Type it in the app and click Pair.
Done. The new screen sits to the RIGHT of your main screen. To move it,
click "Display settings..." in the app and drag the screens.

EVERY DAY
  Open Tablet Monitor and click Start. Click Stop (or close the window) when
  done: the extra screen turns off and your windows move back to the main screen.
  USB cable (faster) or same Wi-Fi - both work. With both, the other one is kept
  as a backup and it switches by itself if one drops.

OPTIONS IN THE APP
  Backup link          keep the other path (cable / Wi-Fi) ready
  Smooth               60 fps over the USB cable (uses more power)
  Keep the extra screen on after Stop

TOUCH ON THE TABLET
  Tap = click            Drag with one finger = drag windows/files
  Long-press = right-click   Two-finger drag = scroll   Two-finger tap = right-click

USB CABLE
  Tablet needs USB debugging ON. The first time it asks "Allow USB
  debugging?" - tap Allow. If Windows does not see the tablet, install
  Google's USB driver (developer.android.com/studio/run/win-usb) or use Wi-Fi.

UNINSTALL
  Settings > Apps > Installed apps > Tablet Monitor > Uninstall.

IF SOMETHING GOES WRONG
  Copy the text under "Details" in the app and send it, plus the file
  C:\VirtualDisplayDriver\setup.log if it exists.

COMMAND LINE (optional, Command Prompt in the install folder)
  tabmon -list                show screens and their numbers
  tabmon -monitor 3           use screen 3 instead of the virtual one
  tabmon -host 192.168.7.69   connect to this tablet address on Wi-Fi
  tabmon -fps 60 -bitrate 6000

FILES
  TabletMonitor.exe  the app window
  tabmon.exe         does the work in the background (includes the Virtual
                     Display Driver, MIT license)
  ffmpeg.exe         screen capture + video encoding (uses your GPU when possible)
  adb.exe + DLLs     USB cable connection (Google Android platform-tools)
  licenses\          licenses
