#!/bin/bash
# Builds build/TabletMonitor.apk without Gradle: aapt2 -> javac -> d8 -> zipalign -> apksigner
set -euo pipefail
cd "$(dirname "$0")"
SDK=${ANDROID_HOME:-$HOME/Android/Sdk}
BT=$SDK/build-tools/35.0.0
JAR=$SDK/platforms/android-35/android.jar
OUT=build

# TLS certificate served by the tablet (self-signed; browsers ask once to trust it)
if [ ! -f assets/server.p12 ]; then
  keytool -J-Dkeystore.pkcs12.legacy -genkeypair -alias server -keyalg RSA -keysize 2048 -validity 3650 \
    -dname "CN=Tablet Monitor" -ext "SAN=dns:localhost,ip:127.0.0.1" \
    -storetype PKCS12 -keystore assets/server.p12 -storepass tabletmonitor -keypass tabletmonitor >/dev/null
fi
# App signing key (kept outside the project's assets)
if [ ! -f signing.p12 ]; then
  keytool -genkeypair -alias app -keyalg RSA -keysize 2048 -validity 10000 -dname "CN=Tablet Monitor" \
    -storetype PKCS12 -keystore signing.p12 -storepass android -keypass android >/dev/null
fi

rm -rf $OUT && mkdir -p $OUT/classes
$BT/aapt2 compile --dir res -o $OUT/res.zip
$BT/aapt2 link -o $OUT/base.apk -I $JAR --manifest AndroidManifest.xml -A assets $OUT/res.zip
javac --release 11 -nowarn -classpath $JAR -d $OUT/classes $(find src -name '*.java')
$BT/d8 --min-api 24 --lib $JAR --output $OUT $(find $OUT/classes -name '*.class')
(cd $OUT && zip -q base.apk classes.dex)
$BT/zipalign -f 4 $OUT/base.apk $OUT/aligned.apk
$BT/apksigner sign --ks signing.p12 --ks-pass pass:android --out $OUT/TabletMonitor.apk $OUT/aligned.apk
echo "Built $OUT/TabletMonitor.apk ($(du -h $OUT/TabletMonitor.apk | cut -f1))"
