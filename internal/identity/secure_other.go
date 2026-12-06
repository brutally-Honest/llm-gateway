//go:build !linux && !darwin

package identity

// Off Linux and macOS the token's owner and mode can't be checked, so nothing is trusted.
func ownedPrivateDir(string) error { return TokenNotFile }

func readToken(string) ([]byte, error) {
	return nil, TokenNotFile
}
