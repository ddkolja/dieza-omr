#!/bin/bash
# Build Dieza ScoreOMR for iOS and macOS and send both to App Store Connect.
#   ./upload.sh <KEY_ID> <ISSUER_ID>     (key file: ~/.appstoreconnect/private_keys/AuthKey_<KEY_ID>.p8)
set -euo pipefail
cd "$(dirname "$0")"
KEY_ID="${1:?KEY_ID}"; ISSUER_ID="${2:?ISSUER_ID}"
BUILD_NUMBER="$(date +%Y%m%d%H%M)"
AUTH=(-allowProvisioningUpdates -authenticationKeyPath "$HOME/.appstoreconnect/private_keys/AuthKey_$KEY_ID.p8"
      -authenticationKeyID "$KEY_ID" -authenticationKeyIssuerID "$ISSUER_ID")
xcodegen generate
for PLATFORM in iOS macOS; do
  echo "→ $PLATFORM, сборка $BUILD_NUMBER"
  xcodebuild archive -project ScoreOMR.xcodeproj -scheme ScoreOMR -configuration Release \
    -destination "generic/platform=$PLATFORM" -archivePath "build/ScoreOMR-$PLATFORM.xcarchive" \
    "${AUTH[@]}" CURRENT_PROJECT_VERSION="$BUILD_NUMBER"
  xcodebuild -exportArchive -archivePath "build/ScoreOMR-$PLATFORM.xcarchive" \
    -exportOptionsPlist ExportOptions.plist -exportPath "build/export-$PLATFORM" "${AUTH[@]}"
done
echo "✓ Сборка $BUILD_NUMBER отправлена"
