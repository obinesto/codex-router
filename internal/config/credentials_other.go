//go:build !windows

package config

import "errors"

var errCredentialsUnavailable = errors.New("Secure credential storage requires Windows.")

func protect(_ []byte, _ bool) ([]byte, error) {
	return nil, errCredentialsUnavailable
}

func restrictCredentialFile(_ string) error {
	return errCredentialsUnavailable
}
