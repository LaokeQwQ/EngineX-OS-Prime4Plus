package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestInstallerHostKeyPinAndSessionTrust(t *testing.T) {
	fixture := func(fill byte) ssh.PublicKey {
		t.Helper()
		key, err := ssh.NewPublicKey(ed25519.PublicKey(bytes.Repeat([]byte{fill}, ed25519.PublicKeySize)))
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	first, other := fixture(1), fixture(2)
	const host = "deck-a"
	o := &options{}
	if err := o.sshHostKeyCallback(host)(host, nil, first); err != nil {
		t.Fatal(err)
	}
	if err := o.sshHostKeyCallback(host)(host, nil, first); err != nil {
		t.Fatalf("same deck on reconnect: %v", err)
	}
	if err := o.sshHostKeyCallback(host)(host, nil, other); !errors.Is(err, errInstallerHostKey) {
		t.Fatal("accepted changed host key for the same deck")
	}
	if err := o.sshHostKeyCallback("deck-b")("deck-b", nil, other); err != nil {
		t.Fatalf("separate deck: %v", err)
	}
	raw := sha256.Sum256(first.Marshal())
	for _, pin := range []string{ssh.FingerprintSHA256(first), hex.EncodeToString(raw[:])} {
		pinned := &options{}
		flags := flag.NewFlagSet("installer", flag.ContinueOnError)
		registerFlags(flags, pinned)
		if err := flags.Parse([]string{"--ssh-host-key", pin}); err != nil {
			t.Fatal(err)
		}
		check := pinned.sshHostKeyCallback(host)
		if !errors.Is(check(host, nil, nil), errInstallerHostKey) || !errors.Is(check(host, nil, other), errInstallerHostKey) {
			t.Fatal("accepted missing or mismatching pinned host key")
		}
		if err := check(host, nil, first); err != nil {
			t.Fatalf("matching pinned key: %v", err)
		}
	}
}
