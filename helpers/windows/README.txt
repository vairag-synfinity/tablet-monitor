TABLET MONITOR FOR WINDOWS
Use your Lenovo tablet as an extra screen with touch control.

FIRST TIME
1. Open the "Tablet Monitor" app on the tablet.
2. Double-click tabmon.exe.
3. Windows asks "Do you want to allow this app to make changes?" - click Yes.
   (If it asks to install device software from "SignPath Foundation",
   click Install.) This adds the extra screen - only the first time.
4. The tablet shows a 6-digit code. Type it in the black tabmon window
   and press Enter.
Done. The new screen sits to the RIGHT of your main screen. To move it,
use Settings > System > Display and drag the screens.

EVERY DAY
  Open the app on the tablet, double-click tabmon.exe.
  USB cable (faster) or same Wi-Fi - both work. If you use both, it keeps
  the other one as a backup and switches by itself if one drops.
  To stop: close the black window (X) or press Ctrl+C in it.
  The extra screen turns off by itself and your windows move back to
  the main screen. It turns on again the next time you start tabmon.

TOUCH ON THE TABLET
  Tap = click            Drag with one finger = drag windows/files
  Long-press = right-click   Two-finger drag = scroll   Two-finger tap = right-click

USB CABLE
  Tablet needs USB debugging ON. The first time it asks "Allow USB
  debugging?" - tap Allow. If Windows does not see the tablet, install
  Google's USB driver (developer.android.com/studio/run/win-usb) or use Wi-Fi.

OPTIONS (Command Prompt in this folder)
  tabmon -list                show screens and their numbers
  tabmon -monitor 3           use screen 3 instead of the virtual one
  tabmon -host 192.168.7.69   connect to this tablet address on Wi-Fi
  tabmon -fps 60 -bitrate 6000   smoother motion (good with the USB cable)
  tabmon -no-backup           don't keep the backup (cable/Wi-Fi) link
  tabmon -keep-screen         leave the extra screen on after closing

IF SOMETHING GOES WRONG
  Send the text in the tabmon window, and the file
  C:\VirtualDisplayDriver\setup.log if it exists.

FILES
  tabmon.exe        this app (includes the Virtual Display Driver, MIT license)
  ffmpeg.exe        screen capture + video encoding (uses your GPU when possible)
  adb.exe + DLLs    USB cable connection (Google Android platform-tools)
  licenses\         licenses
