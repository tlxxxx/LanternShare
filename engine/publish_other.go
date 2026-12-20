//go:build !windows && !linux

package lantern

import "os"

func publishStaged(from, to string) error {
	if err := os.Link(from, to); err != nil {
		return err
	}
	os.Remove(from)
	return nil
}
