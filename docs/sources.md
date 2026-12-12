# PM-JAY senior expansion

The [Prime Minister’s Office launch release](https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3)
published by PIB Delhi on 29 October 2024 describes the expansion to seniors aged
70 and older. See **Background**, first paragraph. The following sentence in
that paragraph confirms income independence.

On 12 December 2026 we copied the portion of the first sentence after the
comma from the rendered English page into [the excerpt](../testdata/policy/pib-2069177.txt).
The [evidence registry](../testdata/policy/evidence.json) records SHA-256 over
that UTF-8 file including its single final LF. The digest covers only this
passage. To audit it, compare the wording to the linked paragraph and run
`sha256sum testdata/policy/pib-2069177.txt` from the repository root.

## Synthetic comparison

Use **29 October 2024** as the fixed evaluation date for both versions.
The launch day is a demonstration assumption for this comparison. Each
synthetic household has one subject. The boolean `previously_eligible`
stands in for an established result under all prior criteria. No earlier
rules are reconstructed. The expansion preserves prior coverage and adds
anyone aged at least 70. This simplified exercise cannot determine real
benefit entitlement.

The [inputs](../testdata/cases/cases.json) and [answer key](../testdata/cases/answers.json)
are separate JSON arrays joined by `id`. Only the inputs go to the evaluator.
Every record carries `synthetic: true`. All IDs and birth dates were created
arithmetically without personal data. A null date means unknown age.

| ID | Date of birth | Age | Old | New | Group |
|---|---|---|---|---|---|
| SYN-001 | 1954-10-30 | 69 | ineligible | ineligible | unchanged |
| SYN-003 | 1954-10-29 | 70 | ineligible | eligible | newly_eligible |
| SYN-005 | missing | unknown | ineligible | unknown | unclear |
| SYN-006 | missing | unknown | eligible | eligible | unchanged |
| SYN-007 | 1954-10-28 | 70 | ineligible | eligible | newly_eligible |

The [generator](../testdata/cases/generate.go) assigns expected verdicts
by hand-labelled cohort, with both prior outcomes per birth date. It never
calls the policy interpreter or a model. Expect 50 newly eligible, 149
unchanged, one unclear and zero losing eligibility.

Regenerate and check offline from the repository root. Go skips testdata
during wildcard discovery, so include the explicit package.

```sh
(cd testdata/cases && go run .)
go test ./testdata/cases ./...
```
