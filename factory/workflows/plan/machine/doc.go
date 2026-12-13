// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package machine is the pure planner state machine: membership, closure sets, the Decision key, the goal
// mapping and brief hash, and the transition table.
//
// Names here follow the design's working text. The vocabulary part may rename them without changing behavior:
//
// TODO(part-vocabulary-and-docset.md): astra B1, vocabulary entries for closure set, request check, lookup flag,
// drain, claim, checkpoint, closure number and the planner signals; "tracking Initiative" for the tracker.
// TODO(part-vocabulary-and-docset.md): neon F8.4, the planner stages, ends and signals in the vocabulary.
// TODO(part-vocabulary-and-docset.md): astra F2, which old planner triggers retire, and backstop_fired's fields.
// TODO(part-vocabulary-and-docset.md): astra F6, "issue T42", and the workflow type name Planner (here Plan).
// TODO(part-vocabulary-and-docset.md): astra F7, both notice and failure counter names.
// TODO(part-vocabulary-and-docset.md): neon F8.2, the hand_back sender, the Decision parent, INPUTS-MISSING.
// TODO(part-vocabulary-and-docset.md): neon F8.1, T8 ends done or removed (here the stage Done), and Go types.
// TODO(part-vocabulary-and-docset.md): neon F8.3, Cedar principal types for the controls and HoldWork's hold.
// TODO(part-vocabulary-and-docset.md): astra F10, revision history out of the design README.
// TODO(part-vocabulary-and-docset.md): astra F11, the missing design pages (briefs, observability, poc).
package machine
