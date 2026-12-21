// Command listkey makes and uses the key pair list reports are sealed to.
//
//	listkey gen -out <file>   writes the private key (hex, mode 0600) and prints "public <hex>"
//	listkey open -key <file>  reads one base64 report per stdin line and prints each URL
//
// The private key must stay out of every git work tree and off every server.
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/nacl/box"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: listkey gen -out <file> | open -key <file>")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "gen":
		file := fs.String("out", "", "private key file to create")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return gen(*file, out)
	case "open":
		file := fs.String("key", "", "private key file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return open(*file, in, out)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func gen(file string, out io.Writer) error {
	if file == "" {
		return errors.New("gen needs -out")
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	for dir := filepath.Dir(abs); ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return fmt.Errorf("refusing to write a private key inside the git work tree %s", dir)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	// O_EXCL: overwriting the key would make every past report unreadable.
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(hex.EncodeToString(priv[:]) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "public %x\n", pub[:])
	return err
}

func open(file string, in io.Reader, out io.Writer) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(b) != 32 {
		return errors.New("key file must hold 64 hex characters")
	}
	priv := (*[32]byte)(b)
	p, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return err
	}
	pub := (*[32]byte)(p)
	sc := bufio.NewScanner(in)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		sealed, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			return fmt.Errorf("line %d: %v", n, err)
		}
		url, ok := box.OpenAnonymous(nil, sealed, pub, priv)
		if !ok {
			return fmt.Errorf("line %d: not sealed to this key", n)
		}
		fmt.Fprintf(out, "%s\n", url)
	}
	return sc.Err()
}
