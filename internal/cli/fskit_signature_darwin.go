//go:build !unsigned_app

package cli

// macOS starts the extension only with the signature of a paid developer.
const fsKitNeedsPaidSignature = true
