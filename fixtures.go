// Package ripple provides the public evidence and synthetic inputs for offline replay.
package ripple

import "embed"

//go:embed schemes testdata/discovery/*.json testdata/policy/evidence.json testdata/policy/pib-2069177.txt testdata/policy/ireland/doh-release-2023.txt testdata/policy/ireland/evidence.json testdata/rules/old-policy.json testdata/rules/new-policy.json testdata/cases/cases.json testdata/cases/ireland/cases.json testdata/cases/ireland/answers.json internal/evalrun/testdata/tests.json
var Replay embed.FS
