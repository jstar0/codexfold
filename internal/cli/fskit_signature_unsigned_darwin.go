//go:build unsigned_app

package cli

// Only for scripts/test-macos-setup.py. GitHub's Macs start an extension without
// the signature, because System Integrity Protection is off there. Nothing that
// people download is built this way.
const fsKitNeedsPaidSignature = false
