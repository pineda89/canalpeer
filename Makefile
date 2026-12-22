export JAVA_HOME ?= $(shell mise where java)
export ANDROID_HOME ?= /opt/homebrew/share/android-commandlinetools
export ANDROID_NDK_HOME ?= $(ANDROID_HOME)/ndk/29.0.14206865
export PATH := $(JAVA_HOME)/bin:$(HOME)/go/bin:$(PATH)
# Nothing from this machine (paths carry the owner's name) may end up in an app:
# -trimpath covers Go sources, and binding from a copy at a neutral path keeps
# the project directory out of the build info gomobile's wrapper module records.
BUILDDIR := /tmp/canalpeer-build

.PHONY: release test snapshot android-aar android-test android-apk android-release desktop-test desktop-mac ios-vendor ios-framework ios-project ios-device

test:
	cd core && go test ./...

# The channels the site knows, built into the apps.
snapshot:
	scripts/snapshot-descriptors.py

# anacrolix/torrent: purego_utp keeps its C++ uTP (go-libutp, via go-utp) out;
# the APK has no libc++_shared.so, so libgojni.so needing it crashes at start.
# (disable_libutp, the old tag, is ignored since anacrolix v1.65.0.)
# -checklinkname=0 lets pion link to net internals on Android.
android-aar: snapshot
	rm -rf $(BUILDDIR) && mkdir -p $(BUILDDIR) android/app/libs
	rsync -a core/ $(BUILDDIR)/core/
	cd $(BUILDDIR)/core && $(HOME)/go/bin/gomobile bind -trimpath -tags purego_utp -ldflags="-s -w -checklinkname=0" -target=android/arm,android/arm64,android/amd64 -androidapi 24 -o $(CURDIR)/android/app/libs/mobile.aar ./mobile
	@for so in $$(unzip -Z1 android/app/libs/mobile.aar 'jni/*/libgojni.so'); do \
	  if unzip -p android/app/libs/mobile.aar $$so | strings | grep -qx 'libc++_shared.so'; then \
	    echo "$$so needs libc++_shared.so (a C++ dependency got in, e.g. go-libutp): the app would crash at start" >&2; exit 1; fi; done

android-test:
	cd android && ./gradlew testDebugUnitTest

android-apk: android-aar
	cd android && ./gradlew assembleDebug

# Publishes VERSION on every platform, in order.
release:
	@test -z "$$(git status --porcelain)" || { echo "commit or stash first: releases build from HEAD" >&2; exit 1; }
	cd core && go run ./cmd/changelog ready "$$(cat ../VERSION)" # notes and date in core/changelog/changelog.json
	$(MAKE) test desktop-test android-test
	scripts/snapshot-descriptors.py
	scripts/publish-android.sh
	scripts/package-desktop.sh publish

android-release: android-aar
	cd android && ./gradlew assembleRelease

desktop-test:
	cd desktop && go test ./...

desktop-mac:
	scripts/package-desktop.sh mac

# VLCKit plays the core's MPEG-TS (AVPlayer only takes HLS); a pinned binary
# from VideoLAN, kept out of git.
VLCKIT := VLCKit-4.0-20261217-1231
VLCKIT_SHA256 := e591ce378ebcb8ee3f8d1317b880cfd9aa40d52a5572a1cf322c8b90de681270

# The zip (874 MB) holds every Apple platform: a new xcframework takes the two
# iOS slices, so its Info.plist lists only those.
ios-vendor:
	@test -d ios/Vendor/VLCKit.xcframework || { \
	  mkdir -p ios/Vendor && cd ios/Vendor && \
	  curl -sSfLO https://download.videolan.org/pub/cocoapods/prod/$(VLCKIT).zip && \
	  echo "$(VLCKIT_SHA256)  $(VLCKIT).zip" | shasum -a 256 -c && \
	  unzip -qo $(VLCKIT).zip COPYING.txt 'VLCKit.xcframework/ios-*/VLCKit.framework/*' -d $(VLCKIT) && \
	  xcodebuild -create-xcframework -output VLCKit.xcframework \
	    -framework $(VLCKIT)/VLCKit.xcframework/ios-arm64/VLCKit.framework \
	    -framework $(VLCKIT)/VLCKit.xcframework/ios-arm64_x86_64-simulator/VLCKit.framework && \
	  mv $(VLCKIT)/COPYING.txt . && \
	  rm -r $(VLCKIT) $(VLCKIT).zip; }

ios-framework: snapshot
	rm -rf $(BUILDDIR) && mkdir -p $(BUILDDIR)
	rsync -a core/ $(BUILDDIR)/core/
	cd $(BUILDDIR)/core && $(HOME)/go/bin/gomobile bind -trimpath -tags purego_utp -ldflags="-s -w -checklinkname=0" -target=ios,iossimulator -iosversion 16.0 -o $(CURDIR)/ios/Frameworks/Mobile.xcframework ./mobile

ios-project: ios-vendor
	python3 scripts/ios-strings.py
	cd ios && CANALPEER_VERSION=$$(cat VERSION) xcodegen generate --quiet

# Debug build on the iPhone connected by cable. TEAM is the Apple ID's personal
# team (Xcode > Settings > Accounts) and DEVICE its UDID (`xcrun devicectl list
# devices`); neither goes in git. The first install needs Developer Mode on and
# the certificate trusted in Settings > General > VPN & Device Management.
ios-device: ios-framework ios-project
	cd ios && xcodebuild -project CanalPeer.xcodeproj -scheme CanalPeer -configuration Debug \
	  -destination id=$(DEVICE) -derivedDataPath build -allowProvisioningUpdates \
	  -allowProvisioningDeviceRegistration DEVELOPMENT_TEAM=$(TEAM) -quiet build
	xcrun devicectl device install app --device $(DEVICE) $(CURDIR)/ios/build/Build/Products/Debug-iphoneos/CanalPeer.app
