//go:build !linux

package main

import "errors"

func recoverOwnerFromSSH(string) error {
	return errors.New("Owner recovery requires Linux and a privileged interactive SSH session")
}
