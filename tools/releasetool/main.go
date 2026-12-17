// Command releasetool manages the in-app updater's signing key and builds the
// signed latest.json manifest during a release.
//
//	go run ./tools/releasetool keygen -out <file>
//	    Creates a new ed25519 key. The private seed (base64) goes to <file>;
//	    the public key is printed for updater/key.go.
//
//	MASH_POTATO_UPDATE_KEY=<base64 seed> go run ./tools/releasetool manifest \
//	    -version 1.2.3 -repo owner/name -dir dist -out dist/latest.json
//	    Signs every release asset in -dir and writes the manifest.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"mash-potato/updater"
)

const keyEnv = "MASH_POTATO_UPDATE_KEY"

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "manifest":
		err = manifest(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasetool:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: releasetool keygen -out <file> | manifest -version <v> -repo <owner/name> -dir <dir> -out <file>")
	os.Exit(2)
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	out := fs.String("out", "", "file to write the private seed (base64) to")
	fs.Parse(args)
	if *out == "" {
		return errors.New("-out is required")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("refusing to overwrite an existing key: %w", err)
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	return nil
}

func manifest(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ExitOnError)
	version := fs.String("version", "", "release version without the leading v")
	repo := fs.String("repo", updater.Repository, "GitHub repository owner/name")
	dir := fs.String("dir", "", "folder with the release assets")
	out := fs.String("out", "", "manifest file to write")
	fs.Parse(args)
	if *version == "" || *dir == "" || *out == "" {
		return errors.New("-version, -dir and -out are required")
	}
	secret := os.Getenv(keyEnv)
	if secret == "" {
		return fmt.Errorf("%s is not set", keyEnv)
	}
	key, err := updater.ParsePrivateKey(secret)
	if err != nil {
		return err
	}
	want, err := updater.ParsePublicKey(updater.PublicKeyBase64)
	if err != nil {
		return err
	}
	if want == nil {
		return errors.New("updater.PublicKeyBase64 is empty: the app would not trust any update")
	}
	m, err := updater.BuildManifest(*version, *repo, *dir, time.Now().UTC().Format(time.RFC3339), key, want)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(*out, append(data, '\n'), 0o644)
}
