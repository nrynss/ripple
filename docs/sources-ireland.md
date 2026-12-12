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
does not say what happens when the sixth birthday is 1 July 2023 itself.

gov.ie refused a direct download with HTTP 403. The archived
[PDF](../testdata/policy/ireland/doh-release-2023.pdf) is a browser print of the
page, saved by the project owner on 12 December 2026. Its digest identifies
that file, not the bytes served by the site.

## Assumptions for the demonstration

These are choices for synthetic data, not official rules.

- **Age boundary:** a child stops being under an age on that birthday.
- **Birthday on the cut-over:** a child whose sixth birthday is 1 July 2023
  has the card extended.
- **Residence:** every synthetic child is ordinarily resident in the State.
- **Other routes:** coverage through a medical card or another route is a flag
  on the synthetic record. Its rules are not evaluated.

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
