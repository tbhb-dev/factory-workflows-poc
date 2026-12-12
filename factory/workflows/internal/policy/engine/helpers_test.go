// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package engine_test

import (
	"io/fs"
	"testing"
	"testing/fstest"

	policydata "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/policy"
)

// policydataWith is the embedded folder plus one more policy file.
func policydataWith(t *testing.T, extra string) fs.FS {
	t.Helper()
	m := fstest.MapFS{"extra.cedar": {Data: []byte(extra)}}
	_ = fs.WalkDir(policydata.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := fs.ReadFile(policydata.FS, p)
			m[p] = &fstest.MapFile{Data: b}
		}
		return nil
	})
	return m
}
