# Experimental upstream kernel lab keys

Public keys for lab-only experimental upstream kernel images (`KERNEL_FLAVOR=upstream`,
ADR 0008). Production release keys from `security/keys/` are never trusted by
upstream-kernel images, and private keys never belong in this repository or in an image.

This directory intentionally holds no `.pub` files in git, so experimental images
built from a plain checkout refuse OS updates until a lab-only public key is supplied
explicitly via `RELEASE_KEYS_DIR`.
