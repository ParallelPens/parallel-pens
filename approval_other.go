//go:build !darwin

package main

import "errors"

func desktopConfirm(title, details string, check bool) error {
	return errors.New("desktop confirmation requires macOS, nothing sent. Run this command in your own terminal without --desktop")
}
