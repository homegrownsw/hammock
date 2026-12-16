// Package browserext keeps the Chrome extensions browser panes load: an unpacked copy of each in one folder,
// installed from the Chrome Web Store (CRX3 files, verified) or copied from a local folder.
package browserext

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
)

// IDFromKey is Chrome's extension id for a public key (SubjectPublicKeyInfo DER): the first 16 bytes of its
// SHA-256, each nibble written as a letter a–p.
func IDFromKey(publicKeyDER []byte) string {
	sum := sha256.Sum256(publicKeyDER)
	return idFromBytes(sum[:16])
}

func idFromBytes(b []byte) string {
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, 'a'+c>>4, 'a'+c&0x0f)
	}
	return string(out)
}

// isID reports whether s is a well-formed extension id, which also makes it safe as a folder name.
func isID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'p' {
			return false
		}
	}
	return true
}

type keyProof struct {
	publicKey []byte
	signature []byte
}

// ParseCRX reads a CRX3 file and verifies it: the proof whose key gives the id the file claims must sign the
// header and the archive. It returns the id, that key (DER) and the ZIP archive.
func ParseCRX(crx []byte) (id string, publicKey []byte, zip []byte, err error) {
	if len(crx) < 12 || string(crx[:4]) != "Cr24" {
		return "", nil, nil, errors.New("not a CRX file")
	}
	if v := binary.LittleEndian.Uint32(crx[4:8]); v != 3 {
		return "", nil, nil, fmt.Errorf("CRX version %d isn't supported, only CRX3", v)
	}
	hlen := uint64(binary.LittleEndian.Uint32(crx[8:12]))
	if hlen > uint64(len(crx)-12) {
		return "", nil, nil, errors.New("CRX header runs past the end of the file")
	}
	header, archive := crx[12:12+hlen], crx[12+hlen:]

	var proofs []keyProof
	var signedData []byte
	err = eachField(header, func(num uint64, data []byte) error {
		switch num {
		case 2: // sha256_with_rsa
			var p keyProof
			if err := eachField(data, func(n uint64, d []byte) error {
				switch n {
				case 1:
					p.publicKey = d
				case 2:
					p.signature = d
				}
				return nil
			}); err != nil {
				return err
			}
			proofs = append(proofs, p)
		case 10000:
			signedData = data
		}
		return nil
	})
	if err != nil {
		return "", nil, nil, fmt.Errorf("CRX header: %w", err)
	}
	var crxID []byte
	if err := eachField(signedData, func(n uint64, d []byte) error {
		if n == 1 {
			crxID = d
		}
		return nil
	}); err != nil {
		return "", nil, nil, fmt.Errorf("CRX signed data: %w", err)
	}
	if len(crxID) != 16 {
		return "", nil, nil, errors.New("CRX has no extension id")
	}
	id = idFromBytes(crxID)

	msg := sha256.New()
	msg.Write([]byte("CRX3 SignedData\x00"))
	var n [4]byte
	binary.LittleEndian.PutUint32(n[:], uint32(len(signedData)))
	msg.Write(n[:])
	msg.Write(signedData)
	msg.Write(archive)
	digest := msg.Sum(nil)

	for _, p := range proofs {
		if IDFromKey(p.publicKey) != id {
			continue
		}
		key, err := x509.ParsePKIXPublicKey(p.publicKey)
		if err != nil {
			return "", nil, nil, fmt.Errorf("CRX public key: %w", err)
		}
		rk, ok := key.(*rsa.PublicKey)
		if !ok {
			return "", nil, nil, errors.New("CRX public key isn't RSA")
		}
		if err := rsa.VerifyPKCS1v15(rk, crypto.SHA256, digest, p.signature); err != nil {
			return "", nil, nil, errors.New("CRX signature doesn't match its contents")
		}
		return id, p.publicKey, archive, nil
	}
	return "", nil, nil, errors.New("CRX isn't signed by its extension's own key")
}

// eachField walks a protobuf message, calling fn with each length-delimited field; other wire types are skipped.
func eachField(b []byte, fn func(num uint64, data []byte) error) error {
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return errors.New("bad field key")
		}
		b = b[n:]
		num, wire := key>>3, key&7
		switch wire {
		case 0:
			_, n := binary.Uvarint(b)
			if n <= 0 {
				return errors.New("bad varint")
			}
			b = b[n:]
		case 1:
			if len(b) < 8 {
				return errors.New("truncated fixed64")
			}
			b = b[8:]
		case 5:
			if len(b) < 4 {
				return errors.New("truncated fixed32")
			}
			b = b[4:]
		case 2:
			l, n := binary.Uvarint(b)
			if n <= 0 || l > uint64(len(b)-n) {
				return errors.New("truncated field")
			}
			data := b[n : n+int(l)]
			b = b[n+int(l):]
			if err := fn(num, data); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported wire type %d", wire)
		}
	}
	return nil
}
