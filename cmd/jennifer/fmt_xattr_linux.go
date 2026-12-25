// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && (!tinygo || tinygo_devtools)

package main

import (
	"bytes"
	"fmt"
	"strings"
	"syscall"
)

const (
	xattrACL     = "system.posix_acl_access"
	xattrSELinux = "security.selinux"
)

// copyXattrs gives the file at to the ACL, the `user.` attributes and the
// SELinux label of the one at from. A label that cannot be set is left to the
// policy. The other attributes belong to the kernel or describe the old
// content (`security.ima`), so they are not copied.
func copyXattrs(from, to string) error {
	names, err := listXattrs(from)
	if err != nil {
		return err
	}
	hasACL := false
	for _, name := range names {
		hasACL = hasACL || name == xattrACL
		if name != xattrACL && name != xattrSELinux && !strings.HasPrefix(name, "user.") {
			continue
		}
		val, err := getXattr(from, name)
		if err != nil {
			return fmt.Errorf("cannot read the file's attribute %s: %w", name, err)
		}
		if have, err := getXattr(to, name); err == nil && bytes.Equal(have, val) {
			continue
		}
		if err := syscall.Setxattr(to, name, val, 0); err != nil && name != xattrSELinux {
			return fmt.Errorf("cannot keep the file's attribute %s: %w", name, err)
		}
	}
	if !hasACL {
		// The directory's default ACL may have given the new file one.
		if have, err := getXattr(to, xattrACL); err == nil && len(have) > 0 {
			return syscall.Removexattr(to, xattrACL)
		}
	}
	return nil
}

// listXattrs returns the names of path's extended attributes, none on a
// filesystem without them.
func listXattrs(path string) ([]string, error) {
	raw, err := readXattr(func(buf []byte) (int, error) { return syscall.Listxattr(path, buf) })
	if err == syscall.ENOTSUP || err == syscall.ENOSYS {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot list the file's attributes: %w", err)
	}
	return strings.FieldsFunc(string(raw), func(r rune) bool { return r == 0 }), nil
}

func getXattr(path, name string) ([]byte, error) {
	return readXattr(func(buf []byte) (int, error) { return syscall.Getxattr(path, name, buf) })
}

// readXattr calls read with a buffer of the size it asks for, again when the
// value grew in between.
func readXattr(read func([]byte) (int, error)) ([]byte, error) {
	for {
		n, err := read(nil)
		if err != nil || n == 0 {
			return nil, err
		}
		buf := make([]byte, n)
		n, err = read(buf)
		if err == syscall.ERANGE {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
}
