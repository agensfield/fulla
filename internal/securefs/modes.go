package securefs

import (
	"fmt"
	"io/fs"
	"os"
)

func inspectModeFile(root *os.Root, name string, info fs.FileInfo) (*os.File, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Mode() != info.Mode() {
		f.Close()
		return nil, fmt.Errorf("path changed during mode inspection: %s", name)
	}
	if err := rejectACL(f, name); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func rejectACL(f *os.File, name string) error {
	acl, err := hasACL(f)
	if err != nil {
		return fmt.Errorf("cannot inspect ACL: %s: %w", name, err)
	}
	if acl {
		return fmt.Errorf("ACL-bearing private path requires manual review: %s", name)
	}
	return nil
}
