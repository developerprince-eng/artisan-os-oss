# Release keys

Put the **public** keys nodes accept OS releases from here, as `*.pub` files (`cosign generate-key-pair`),
or point `RELEASE_KEYS_DIR` at another directory when building. They end up in
`/usr/lib/artisan/release-keys`. Private keys never belong in this repository or in an image.

There is no release key yet, so images built from a plain checkout refuse every OS update.

To replace a key: ship a release that holds both public keys, signed with the old one; once every node runs
it, sign with the new one; then ship a release without the old key.
