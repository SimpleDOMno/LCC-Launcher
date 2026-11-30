//go:build !testkey

package launcher

import _ "embed"

// embeddedPublicKey verifies the signed manifests (the real release key).
//
//go:embed public.pem
var embeddedPublicKey []byte
