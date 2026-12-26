package deezer

import (
	"bytes"
	"crypto/cipher"
	"testing"

	"golang.org/x/crypto/blowfish"
)

func TestDecryptStripeBufferedMultiStripe(t *testing.T) {
	key := blowfishKey("123456789")
	bf, err := blowfish.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	// >128 KiB + non-multiple-of-2048 tail exercises multiple 64 KiB bufio flushes,
	// multiple encrypted/unencrypted stripes, CBC IV reset, and partial final chunk.
	plain := make([]byte, 2048*70+333)
	for i := range plain {
		plain[i] = byte((i*31 + 17) & 0xff)
	}
	encrypted := bytes.Clone(plain)
	iv := []byte{0, 1, 2, 3, 4, 5, 6, 7}
	for i := 0; i*2048+2048 <= len(encrypted); i++ {
		if i%3 == 0 {
			chunk := encrypted[i*2048 : (i+1)*2048]
			cipher.NewCBCEncrypter(bf, iv).CryptBlocks(chunk, chunk)
		}
	}
	if bytes.Equal(encrypted, plain) {
		t.Fatal("test fixture was not encrypted")
	}

	var out bytes.Buffer
	if err := decryptStripe(bytes.NewReader(encrypted), &out, key); err != nil {
		t.Fatalf("decryptStripe: %v", err)
	}
	if !bytes.Equal(out.Bytes(), plain) {
		t.Fatalf("decrypted output mismatch: got %d bytes, want %d bytes", out.Len(), len(plain))
	}
}
