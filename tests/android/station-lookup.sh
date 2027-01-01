#!/usr/bin/env bash
# 先运行 apps/android/build.sh；匹配逻辑在宿主 JVM 上使用合成数据测试。
set -euo pipefail
cd "$(dirname "$0")/../../apps/android"
sdk="${ANDROID_SDK_ROOT:-${ANDROID_HOME:-$HOME/android-sdk}}"
platform="$sdk/platforms/android-34/android.jar"
out=build/station-lookup-test
mkdir -p "$out"
javac --release 11 -encoding UTF-8 -classpath "$platform:build/classes" -d "$out" \
  ../../tests/android/StationLookupTest.java
java -cp "$out:build/classes:$platform" org.chelaileopen.app.core.StationLookupTest
