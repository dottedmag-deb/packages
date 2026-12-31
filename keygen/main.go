// Command keygen writes an ASCII-armored APT_SIGNING_KEY to stdout.
package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/dottedmag/must"
)

func main() {
	config := &packet.Config{Algorithm: packet.PubKeyAlgoRSA, RSABits: 4096}
	key := must.OK1(openpgp.NewEntity("deb.dottedmag.net", "", "", config))
	key.Subkeys = nil // APT only needs the primary signing key.

	var secret bytes.Buffer
	w := must.OK1(armor.Encode(&secret, openpgp.PrivateKeyType, nil))
	must.OK(key.SerializePrivateWithoutSigning(w, config))
	must.OK(w.Close())
	must.OK1(fmt.Fprintln(os.Stdout, secret.String()))
	fmt.Fprintf(os.Stderr, "Fingerprint: %X\n", key.PrimaryKey.Fingerprint)
}
