# Ireland GP Visit Card, under-six to under-eight

This note covers the evidence for Ripple's second scheme. The
[evidence registry](../testdata/policy/ireland/evidence.json) lists each source,
passage and SHA-256. The digests cover the whole archived file, retrieved on
12 December 2026. Passages are quoted from those files. Nothing here can
determine a real child's entitlement.

## The two versions

| Version | Age | In force | Notice published | Rule | Date |
|---|---|---|---|---|---|
| Baseline | under 6 | 1 July 2015 | 26 June 2015 | Act 2014, section 5 | S.I. 267/2015, article 2 |
| Expansion | under 8 | 11 August 2023 | 11 August 2023 | Act 2020, section 4(b) | S.I. 401/2023, article 2 |

The publication dates are those of the commencement order notices in Iris
Oifigiúil. The Acts were enacted earlier, on 28 July 2014 and 2 August 2020.
The sections quoted below did not take effect on those dates.

Baseline, [Health (General Practitioner Service) Act 2014](https://www.irishstatutebook.ie/eli/2014/act/28/enacted/en/print),
section 5, inserting section 58B(1) into the Health Act 1970:

> The Health Service Executive shall make available without charge a general
> practitioner medical and surgical service for a person who is ordinarily
> resident in the State and has not attained the age of six years.

[S.I. No. 267/2015](https://www.irishstatutebook.ie/eli/2015/si/267/made/en/print)
brought section 5 into operation on 1 July 2015.

Expansion, [Act No. 11 of 2020](https://www.irishstatutebook.ie/eli/2020/act/11/enacted/en/print),
section 4(b):

> in subsection (1) of section 58B, by the substitution of “eight years” for
> “six years”.

[S.I. No. 401/2023](https://www.irishstatutebook.ie/eli/2023/si/401/made/en/print)
appointed 11 August 2023 for section 4.

The same Act provides for later steps to ten and thirteen years. The
[commencement table](https://www.irishstatutebook.ie/eli/isbc/2020_11.html),
updated to 7 December 2026, shows sections 5 and 6 as not yet commenced.

## Scope of the age pathway

The statute turns on age and ordinary residence in the State. The
[HSE under-8s page](https://www2.hse.ie/services/schemes-allowances/gp-visit-cards/under-8s/)
says all children under 8 living in Ireland can get the card, and that a child
must live in Ireland and intend to live there for at least one year. It also
says medication costs and hospital charges are not covered. The page states no
publication or review date, so it shows the position when retrieved and not on
11 August 2023.

## Other eligibility routes

A child can have free GP care without this card. The HSE under-8s page says a
child with a medical card does not need to register. The
[HSE GP visit card page](https://www2.hse.ie/services/schemes-allowances/gp-visit-cards/gp-visit-cards/)
lists a general card for ages 8 to 69, an over-70s card and a carers card. The
archived sources do not give the income tests for medical cards or the general
card, and Ripple does not reconstruct them.

## Registration and automatic extension

Entitlement and holding a card are separate. The statute creates the
entitlement. The HSE page describes registration, which needs the parent's PPS
number, the child's PPS number and the GP's name. A baby under four months can
register before having a PPS number. The
[GP Agreement 2023](https://assets.hse.ie/media/documents/GP_Agreement_2023.pdf),
section 9.1, set registration of children aged 6 and 7 to start on 11 August
2023. That agreement is dated 3 July 2023 and records the plan made then.

The Department of Health
[release](https://www.gov.ie/en/department-of-health/press-releases/minister-for-health-encourages-families-to-register-for-free-gp-care-for-children-aged-6-and-7/),
published 11 August 2023 and last updated 15 August 2023, states the
administrative arrangement for existing cards:

> children who turned 6 after 1 July 2023 will have their cards extended
> automatically by the HSE.

It also says:

> If a child turned 6 before 1 July 2023, they would need to be registered for
> an Under 8s GP visit card.

So a child under eight can be entitled and still need to register. The release
has no explicit rule for a sixth birthday on 1 July 2023 itself. Its notes do say:

> Under 6s GP visit cards valid up to Saturday 1 July 2023, will be
> automatically extended.

This supports extending the card in that case, but does not settle it. Read
literally, it could also cover cards that ended earlier, but the release says
children who turned 6 before 1 July need to register.

gov.ie refused a direct download with HTTP 403. The archived
[PDF](../testdata/policy/ireland/doh-release-2023.pdf) is a browser print of the
page, saved by the project owner on 12 December 2026. Its digest identifies
that file, not the bytes served by the site.

## Assumptions for the demonstration

These are choices for synthetic data, not official rules.

- **Age boundary:** a child stops being under an age on that birthday.
- **Birthday on the cut-over:** a child whose sixth birthday is 1 July 2023
  has the card extended. The notes quoted above support this but do not settle it.
- **Residence:** every synthetic child is ordinarily resident in the State.
- **Other routes:** coverage through a medical card or another route is a flag
  on the synthetic record. Its rules are not evaluated.
- **Follow-up for other routes:** a child covered by another route needs no card
  registration. The HSE page says this only for a medical card.
- **Card record:** the card flag means the child was registered for an under-six
  card at some point. Without an extension, that card ends on the sixth birthday.

## Synthetic cases

The [inputs](../testdata/cases/ireland/cases.json) hold 200 invented children, and
the [answer key](../testdata/cases/ireland/answers.json) holds the expected results.
They are joined by `id`. IDs start with `SYN-IE-`, so they cannot be confused with
the Indian cases. Every record carries `synthetic: true`, and all dates come from
arithmetic, not from real people.

Both versions are evaluated on **11 August 2023**, the day the expansion took
effect. Each input has a date of birth, or null if it is missing, and two flags:
`under_six_card` and `other_route`.

Eligibility and follow-up are separate answers. `follow_up` is one of:

- `register`: the child would need to be registered to get this card.
- `extended`: the existing card would be extended automatically.
- `none`: no follow-up for this card. The child has one, is covered another way, or
  is too old for it.
- `unclear`: in this synthetic set, the date of birth is missing and no
  other route covers the child (see Registration guidance below for the
  full consulted-facts order).

| ID | Date of birth | Age | Under-six card | Other route | Old | New | Group | Follow-up |
|---|---|---|---|---|---|---|---|---|
| SYN-IE-004 | 2017-08-12 | 5 | no | no | eligible | eligible | unchanged | register |
| SYN-IE-005 | 2017-08-12 | 5 | yes | no | eligible | eligible | unchanged | none |
| SYN-IE-007 | 2017-08-11 | 6 | no | no | ineligible | eligible | newly_eligible | register |
| SYN-IE-008 | 2017-08-11 | 6 | yes | no | ineligible | eligible | newly_eligible | extended |
| SYN-IE-009 | 2017-08-11 | 6 | no | yes | eligible | eligible | unchanged | none |
| SYN-IE-017 | 2017-07-01 | 6 | yes | no | ineligible | eligible | newly_eligible | extended |
| SYN-IE-020 | 2017-06-30 | 6 | yes | no | ineligible | eligible | newly_eligible | register |
| SYN-IE-025 | 2015-08-12 | 7 | no | no | ineligible | eligible | newly_eligible | register |
| SYN-IE-028 | 2015-08-11 | 8 | no | no | ineligible | ineligible | unchanged | none |
| SYN-IE-034 | missing | unknown | no | no | unknown | unknown | unclear | unclear |
| SYN-IE-036 | missing | unknown | no | yes | eligible | eligible | unchanged | none |
| SYN-IE-200 | 2017-06-30 | 6 | yes | yes | eligible | eligible | unchanged | none |

Expect 98 newly eligible, 100 unchanged, two unclear and none losing eligibility.
For follow-up, expect 104 to register, 16 extended, 78 with no follow-up and two
unclear. These counts describe the invented cases only. They say nothing about how
many real families were affected.

The [generator](../testdata/cases/ireland/generate.go) labels each cohort by hand.
It never calls Ripple's rule engine or a model. The test works out each answer
again from the published dates and the assumptions above. To regenerate and check:

```sh
(cd testdata/cases/ireland && go run .)
go test ./testdata/cases/ireland
```

## Scheme encoding (T9.4, #67)

The registered bundle is in [`schemes/ireland/`](../schemes/ireland/scheme.json)
(`id: ireland`, fields `date_of_birth`, `under_six_card` and `other_route`; the
two booleans are required). Both versions are evaluated on 11 August 2023, the
day the expansion took effect, so the baseline and the amendment are judged
on the same day.

- Baseline (`old-policy.json`, from 1 July 2015):
  `any[lt(age_on_date, 6), eq(other_route, true)]`, both citing clause
  `baseline` with the Act 2014 section 5 passage quoted above from
  `evidence.json`.
- Amendment (`new-policy.json`, from 11 August 2023): `any[` that baseline
  tree verbatim, `lt(age_on_date, 8)]`, the last citing clause `expansion`
  with the fragment "children aged under 8 in Ireland" from the pinned
  Department of Health release text.

`other_route` is a synthetic abstraction, not an evaluated rule: it records
that free GP care is already established another way, for example through a
medical card. The income and other tests behind those routes are not
reconstructed, and no passage in this bundle purports to state them.
`under_six_card` is likewise carried on the record but referenced by neither
expression, so eligibility never depends on it.

`follow_up` is not policy output. The policies answer only eligible,
ineligible or unknown; whether a family must register, or has a card extended
automatically, is the hand-labelled answer key's separate question. The
1 July and 30 June cohorts therefore share eligibility verdicts while differing
in follow-up. The scheme test counts `follow_up` (104 register, 16 extended,
78 none, 2 unclear) from `answers.json` itself, not from the evaluator.

That release also says its underlying count "excludes children who hold a
medical card". Those children are the baseline `other_route` population, so
the Irish adapter records the exact counting sentence against the archived
release digest. The replay skips that sentence once when scanning for
exclusions. Live releases and revised text receive the full scan.

Evidence run offline on 13 December 2026: the 18-check suite in
`tests.json` (digest pinned in the manifest) covers the fifth, sixth, seventh
and eighth birthdays, the 1 July 2023 cut-over pair, missing dates of birth
and `other_route` at and after the eighth birthday, with card true/false
pairs at the sixth and eighth birthdays; an inclusive-bound mutant
(`lte(age_on_date, 8)`) fails that suite; and the one `cmd/ripple-eval`
binary passes both this scheme (11 August 2023) and PM-JAY (29 October 2024)
in `tests/e2e`.

## Registration guidance (T9.7, #69)

The case detail shows the reviewer why a family needs registration
guidance, or why an existing card continues, before they speak to the
family. This is the optional `Guidance` capability in
`scheme.GuidanceAdapter`; the Ireland adapter implements it and PM-JAY does
not, so the PM-JAY panel stays absent. Guidance is reviewer advice only:
it never changes the eligibility verdict, and neither policy reads
`under_six_card`. It uses only the documented facts on the synthetic
record (`date_of_birth`, `under_six_card`, `other_route`) at the scheme
evaluation date, 11 August 2023.

Guidance consults facts in the following order, and a fact after a
short-circuit is not consulted. Missing or malformed facts yield
`unclear` only where they are actually consulted, never a guessed
`register` or `extended`:

1. `other_route` missing or not a boolean -> `unclear`; `other_route`
   true -> `none` (`date_of_birth`, `under_six_card` and the evaluation
   date are not consulted).
2. `date_of_birth` missing, malformed (digit-only `YYYY-MM-DD` segments;
   signs such as `+8` are rejected), or after the evaluation date ->
   `unclear`. A malformed evaluation date also yields `unclear`.
3. Age 8 or older at the evaluation date -> `none` (`under_six_card` is
   not consulted).
4. `under_six_card` missing or not a boolean, where consulted (age
   under 8) -> `unclear`.
5. Age under 6: card -> `none`, no card -> `register`. Age 6 or 7:
   card and turned 6 on or after 1 July 2023 -> `extended`, otherwise
   `register`.

The `unclear` title and body are cause-generic ("Registration guidance
is unclear" / "The available case facts are missing or cannot be read…")
for every unclear path above: they do not blame the date of birth
specifically and do not instruct the family to register.

| Follow-up | When | Evidence |
|---|---|---|
| `register` | Step 5: under 6 without a card; 6 or 7 without a card; or 6 or 7 with a card whose sixth birthday was before 1 July 2023 | The release: a child who turned 6 before 1 July 2023 "would need to be registered for an Under 8s GP visit card"; the HSE under-8s page for registration itself |
| `extended` | Step 5: 6 or 7 with a card whose sixth birthday was on or after 1 July 2023 | The release: children who turned 6 after 1 July 2023 "will have their cards extended automatically by the HSE". The 1 July case itself is included on the strength of the release notes ("valid up to Saturday 1 July 2023, will be automatically extended"), which support but do not settle it — the same assumption as the answer key above |
| `none` | Step 1: covered another way (`other_route` true, other facts not consulted); step 3: 8 or older, where this change does not apply (card flag not consulted; separate general routes exist for older ages); or step 5: under 6 with a current card | The HSE under-8s page: a child with a medical card does not need to register. The other-route generalisation is the assumption stated above |
| `unclear` | Steps 1, 2 or 4: a consulted fact is missing or malformed — `other_route` missing/non-boolean; `date_of_birth` missing/malformed/after the evaluation date, or a malformed evaluation date, when `other_route` is false; or `under_six_card` missing/non-boolean when under 8 | No documented basis to advise either way |

Extended guidance says plainly that the family does not need to register
for this change. Register and extended guidance link to the
[HSE under-8s page](https://www2.hse.ie/services/schemes-allowances/gp-visit-cards/under-8s/);
`none` and `unclear` carry no link.

The family-facing draft stays the one reviewed English template, which
already hedges both outcomes ("check whether your child needs to be
registered … or will have an existing card extended automatically"). Code
never generates per-case family wording: the guidance tells the caseworker
which branch the template's condition resolves to. Locales the template
checker cannot verify are refused at load until checker support is
added: the outreach scripts map only `en` and `ml`, so a `ga` bundle is
refused at scheme load, and a `ga` draft is rejected by UI validation.
No Irish-language template is added. The labelled manual-translation
queue instead covers translation failures for supported languages —
for example, a PM-JAY `ml` provider failure produces a manual-translation
draft, which cannot be approved. A
translator — reviewed template, replay or live provider — only ever
receives the English template with `{{case_id}}` intact; the case
identifier is filled locally afterwards, and tests pin that no case facts
appear in provider requests.

Evidence run offline on 13 December 2026: `TestIrelandGuidanceMatchesAnswers`
reproduces all 200 hand-labelled follow-ups, the boundary table covers the
sixth and eighth birthdays and the 1 July cut-over pair, and the HTTP
tests exercise the detail panel data, MCP `explain_case`, holds, stale
decisions and draft approval for both schemes.

## Personal data

The archive holds published legislation, an agreement and public service pages.
It names office holders who made the instruments and gives institutional
contact addresses. It holds no data about patients, children or applicants.
The automated scan reads the archived files and the text extracted from each
PDF.

## Audit offline

```sh
go test ./testdata/policy/ireland
```

The test checks every digest and finds each passage in the archived page, or in
the text extracted from a PDF. It does not repeat the extraction. To check that
a text file matches its PDF, run this from the repository root. No output means
they match with the same `pdftotext` version (26.11.0 here).

```sh
pdftotext -layout testdata/policy/ireland/doh-release-2023.pdf - | diff - testdata/policy/ireland/doh-release-2023.txt
```

```sh
pdftotext -layout testdata/policy/ireland/gp-agreement-2023.pdf - | diff - testdata/policy/ireland/gp-agreement-2023.txt
```
