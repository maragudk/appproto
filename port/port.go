// Package port picks local ports that differ between checkouts of the repository.
package port

import (
	"os"

	"maragu.dev/errors"
)

// Local port for the given name in the working directory, so checkouts in different directories don't collide.
func Local(name string) (int, error) {
	dir, err := os.Getwd()
	if err != nil {
		return 0, errors.Wrap(err, "error getting working directory")
	}
	return Hash(dir, name), nil
}

// Hash the given name in the given directory into a port between 20000 and 29999.
// The hash is the POSIX cksum checksum, so a shell gets the same port from
// printf '%s' "$PWD/$name" | cksum | awk '{ print 20000 + $1 % 10000 }'.
func Hash(dir, name string) int {
	b := []byte(dir + "/" + name)

	// cksum appends the length to the data, least significant byte first, without trailing zero bytes.
	for n := len(b); n > 0; n >>= 8 {
		b = append(b, byte(n))
	}

	var crc uint32
	for _, c := range b {
		crc ^= uint32(c) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}

	return 20000 + int(^crc%10000)
}
