//go:build !linux && !darwin

package identity

import "errors"

// Off Linux and macOS the token's owner and mode can't be checked, so nothing is trusted.
func ownedPrivateDir(string) error { return errors.New("identity checks need Linux or macOS") }

func readToken(string) ([]byte, error) {
	return nil, errors.New("identity checks need Linux or macOS")
}
