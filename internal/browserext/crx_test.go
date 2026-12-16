package browserext

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"strings"
	"sync"
	"testing"
)

var (
	keysOnce sync.Once
	keys     [3]*rsa.PrivateKey
)

// testKey returns one of a few RSA keys made once per run: making them is the slow part.
func testKey(t *testing.T, i int) *rsa.PrivateKey {
	t.Helper()
	keysOnce.Do(func() {
		for n := range keys {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				panic(err)
			}
			keys[n] = k
		}
	})
	return keys[i]
}

func pubDER(t *testing.T, k *rsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func pbField(b []byte, num uint64, data []byte) []byte {
	b = binary.AppendUvarint(b, num<<3|2)
	b = binary.AppendUvarint(b, uint64(len(data)))
	return append(b, data...)
}

type zipEntry struct {
	name, body string
	mode       uint32 // unix mode bits, 0 for a plain file
}

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.CreatorVersion = 3 << 8 // unix
			h.ExternalAttrs = e.mode << 16
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type crxOpts struct {
	idKey     *rsa.PrivateKey // whose id the file claims
	proofKey  *rsa.PrivateKey // whose public key is in the proof
	signKey   *rsa.PrivateKey // who signed it
	publisher bool            // add a second proof, like the Web Store's own, that isn't checked
	version   uint32
}

// makeCRX builds a CRX3 file the way Chrome's packer does.
func makeCRX(t *testing.T, archive []byte, o crxOpts) []byte {
	t.Helper()
	if o.proofKey == nil {
		o.proofKey = o.idKey
	}
	if o.signKey == nil {
		o.signKey = o.proofKey
	}
	if o.version == 0 {
		o.version = 3
	}
	sum := sha256.Sum256(pubDER(t, o.idKey))
	signed := pbField(nil, 1, sum[:16])

	h := sha256.New()
	h.Write([]byte("CRX3 SignedData\x00"))
	var n [4]byte
	binary.LittleEndian.PutUint32(n[:], uint32(len(signed)))
	h.Write(n[:])
	h.Write(signed)
	h.Write(archive)
	sig, err := rsa.SignPKCS1v15(rand.Reader, o.signKey, crypto.SHA256, h.Sum(nil))
	if err != nil {
		t.Fatal(err)
	}

	var header []byte
	if o.publisher {
		other := testKey(t, 2)
		header = pbField(header, 2, pbField(pbField(nil, 1, pubDER(t, other)), 2, []byte("not checked")))
	}
	header = pbField(header, 2, pbField(pbField(nil, 1, pubDER(t, o.proofKey)), 2, sig))
	header = binary.AppendUvarint(header, 7<<3|0) // an unknown varint field, to skip
	header = binary.AppendUvarint(header, 300)
	header = pbField(header, 10000, signed)

	out := []byte("Cr24")
	out = binary.LittleEndian.AppendUint32(out, o.version)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(header)))
	out = append(out, header...)
	return append(out, archive...)
}

func TestIDFromKey(t *testing.T) {
	id := IDFromKey([]byte("made-up key"))
	if !isID(id) {
		t.Fatalf("IDFromKey = %q, not 32 letters a–p", id)
	}
	sum := sha256.Sum256([]byte("made-up key"))
	if id[0] != 'a'+sum[0]>>4 || id[1] != 'a'+sum[0]&0x0f {
		t.Errorf("IDFromKey = %q doesn't start with the hash's first byte %02x", id, sum[0])
	}
}

func TestParseCRX(t *testing.T) {
	archive := makeZip(t, zipEntry{name: "manifest.json", body: `{"name":"Sample","version":"1.0","manifest_version":3}`})
	k0, k1 := testKey(t, 0), testKey(t, 1)
	tampered := makeCRX(t, archive, crxOpts{idKey: k0})
	tampered[len(tampered)-30] ^= 0xff
	crx2 := makeCRX(t, archive, crxOpts{idKey: k0, version: 2})

	tests := []struct {
		name    string
		crx     []byte
		wantErr string
	}{
		{"valid", makeCRX(t, archive, crxOpts{idKey: k0}), ""},
		{"valid beside the publisher's proof", makeCRX(t, archive, crxOpts{idKey: k0, publisher: true}), ""},
		{"tampered archive", tampered, "signature"},
		{"proof from another key", makeCRX(t, archive, crxOpts{idKey: k0, proofKey: k1}), "own key"},
		{"signed by another key", makeCRX(t, archive, crxOpts{idKey: k0, signKey: k1}), "signature"},
		{"CRX2", crx2, "version 2"},
		{"not a CRX", archive, "not a CRX"},
		{"truncated header", makeCRX(t, archive, crxOpts{idKey: k0})[:40], "past the end"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, key, zipData, err := ParseCRX(tt.crx)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one mentioning %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := IDFromKey(pubDER(t, k0)); id != want {
				t.Errorf("id = %s, want %s", id, want)
			}
			if !bytes.Equal(key, pubDER(t, k0)) {
				t.Error("public key isn't the extension's")
			}
			if !bytes.Equal(zipData, archive) {
				t.Error("archive differs")
			}
		})
	}
}
