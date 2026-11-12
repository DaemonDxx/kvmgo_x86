package vnc

import (
	"bufio"
	"bytes"
	"crypto/des"
	"crypto/subtle"
	"fmt"
	"os"
	"strings"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
)

// makeDESKey builds the VNC DES key from a password. The password is padded
// with zeroes (or truncated) to eight bytes and the bits of every byte are
// reversed, as required by the RFB VNCAuth challenge.
func makeDESKey(passwd []byte) [8]byte {
	var key [8]byte
	for i := range key {
		var value byte
		if i < len(passwd) {
			value = passwd[i]
		}
		key[i] = reverseBits(value)
	}
	return key
}

func reverseBits(value byte) byte {
	var out byte
	for bit := 0; bit < 8; bit++ {
		if value&(1<<bit) != 0 {
			out |= 1 << (7 - bit)
		}
	}
	return out
}

// encryptChallenge encrypts the two 8-byte halves of a VNC challenge with
// DES in ECB mode.
func encryptChallenge(challenge []byte, passwd []byte) []byte {
	key := makeDESKey(passwd)
	block, err := des.NewCipher(key[:])
	if err != nil {
		// des.NewCipher only rejects invalid key sizes, and the key is always
		// eight bytes here.
		panic(err)
	}
	response := make([]byte, 16)
	block.Encrypt(response[:8], challenge[:8])
	block.Encrypt(response[8:], challenge[8:16])
	return response
}

func checkVNCAuth(passwords [][]byte, challenge, response []byte) bool {
	if len(challenge) != 16 || len(response) != 16 {
		return false
	}
	allow := false
	for _, passwd := range passwords {
		expected := encryptChallenge(challenge, passwd)
		if subtle.ConstantTimeCompare(expected, response) == 1 {
			allow = true
		}
	}
	return allow
}

// readVNCPasswords parses a VNCAuth password file. It supports comments,
// blank lines and the old "password -> note" format used by ipmipasswd.
func readVNCPasswords(path string) ([][]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("can't read VNCAuth password file: %w", err)
	}
	var passwords [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if before, _, found := strings.Cut(line, " -> "); found {
			line = before
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		passwords = append(passwords, []byte(line))
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("can't read VNCAuth password file: %w", err)
	}
	return passwords, nil
}

// vncAuthFunc loads the password file and returns a callback for the RFB
// handshake. A nil callback means that VNCAuth is disabled or has no
// passwords.
func vncAuthFunc(enabled bool, path string) (rfb.VNCAuthFunc, error) {
	if !enabled {
		return nil, nil
	}
	passwords, err := readVNCPasswords(path)
	if err != nil {
		return nil, err
	}
	if len(passwords) == 0 {
		return nil, nil
	}
	return func(challenge, response []byte) (bool, error) {
		return checkVNCAuth(passwords, challenge, response), nil
	}, nil
}
