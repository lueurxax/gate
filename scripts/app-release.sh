#!/bin/bash
# Builds the iPhone app for people, not for tests.
#
#   scripts/app-release.sh phone
#     installs it on the iPhone that this Mac knows: connected by a cable or on
#     the same network. The team must have this iPhone in its Apple account.
#   scripts/app-release.sh testflight
#     uploads it to App Store Connect. Only internal testers get this build,
#     and it works for 90 days.
#
# The number of the build is 71 plus the number of commits: build 71 has already
# been uploaded, and App Store Connect takes only higher numbers. Changes have to
# be committed first. Xcode must be signed in to the Apple account of the team:
# it makes the certificates and the profiles. Takes one to three minutes.
set -euo pipefail
cd "$(dirname "$0")/.."
target=${1:-}
[[ $# = 1 && $target =~ ^(phone|testflight)$ ]] || { echo "usage: $0 phone|testflight" >&2; exit 2; }
fail() { echo "FAILED: $*" >&2; exit 1; }

changes=$(git status --porcelain) || fail "this needs a clone made with git, because it counts the commits"
[ -z "$changes" ] || fail "there are changes that are not committed"
number=$((71 + $(git rev-list --count HEAD)))
work=$(mktemp -d "${TMPDIR:-/tmp}/gate-app-release.XXXXXX")
trap 'rm -rf "$work"' EXIT

if [ "$target" = phone ]; then
  xcrun devicectl list devices --quiet --json-output "$work/devices.json"
  phone=$(python3 - "$work/devices.json" <<'PY'
import json, sys

for device in json.load(open(sys.argv[1]))["result"]["devices"]:
    hardware = device["hardwareProperties"]
    if (hardware.get("deviceType"), hardware.get("reality")) == ("iPhone", "physical") and device["connectionProperties"].get("tunnelState") != "unavailable":
        print(device["identifier"])
PY
  )
  [ "$(grep -c . <<< "$phone")" = 1 ] || fail "there must be one iPhone, found: $(grep -c . <<< "$phone")"
fi

# xcode ARGUMENTS... prints only the errors.
xcode() { xcodebuild "$@" -allowProvisioningUpdates > "$work/log" 2>&1 || fail "$(grep -E '(^|: )error:' "$work/log" | sort -u | head -5 || tail -5 "$work/log")"; }

echo "building number $number"
xcode archive -project ios/Gate.xcodeproj -scheme Gate -destination 'generic/platform=iOS' -derivedDataPath ios/build \
  -archivePath "$work/Gate.xcarchive" CURRENT_PROJECT_VERSION="$number"
echo "signing it for $target"
xcode -exportArchive -archivePath "$work/Gate.xcarchive" -exportPath "$work/export" -exportOptionsPlist "ios/ExportOptions-$target.plist"
if [ "$target" = testflight ]; then
  echo "uploaded: in a few minutes it will be in https://appstoreconnect.apple.com/apps"
  exit
fi

ditto -x -k "$work/export/Gate.ipa" "$work"
app=$work/Payload/Gate.app
# With a profile for development the phone would get a token for the test
# servers of Apple, and notifications would never come.
service=$(codesign -d --entitlements - --xml "$app" 2> "$work/log" | plutil -extract aps-environment raw -o - -)
[ "$service" = production ] || fail "the app is signed for the push service \"$service\""
xcrun devicectl device install app --device "$phone" "$app" --quiet
echo "installed"
