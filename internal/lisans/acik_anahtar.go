package lisans

import (
	"crypto/ed25519"
	"encoding/base64"
)

// AcikAnahtarB64 is the vendor's Ed25519 public key. Licenses signed with
// the matching private key (kept offline by the vendor, never in this
// repository) are accepted. Print it with: kalkan-lisans anahtar-goster
const AcikAnahtarB64 = "+Kf9EJEZdjf5Rq/OdFMISv1YWaUZg1ELpAmIcdRVl3g="

var acikAnahtar = mustKey(AcikAnahtarB64)

func mustKey(s string) ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || (len(b) != 0 && len(b) != ed25519.PublicKeySize) {
		panic("lisans: gömülü açık anahtar bozuk")
	}
	return ed25519.PublicKey(b)
}
