// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package policydata embeds the Cedar schema, policies, role data and case table. It holds no logic: go:embed
// can't reach a parent directory, so the engine imports this package for the files.
package policydata

import "embed"

// FS holds every policy file in this folder.
//
//go:embed factory.cedarschema *.cedar roles.json cases.json
var FS embed.FS
