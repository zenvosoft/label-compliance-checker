# Label Compliance Checker

Compares the text of a label with the approved wording of the product, market and language. It shows word by word what was changed, what is missing, which old wording is still there and what nobody approved.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data. It has not been used in production: try it with
labels whose mistakes you know first.

## Features

- **Wording library**: warnings, storage, claims and other statements, with a version history for each language, a source and approval by a second person.
- **Two kinds of comparison** for each statement: words, numbers and symbols, or every character.
- **Fields** in the wording, such as `{net_quantity}` from the product data, `{number}` and `{any}` for a lot code.
- **Specifications** by product and market: which statements are mandatory or optional, in all languages of the market.
- **Findings**: missing, changed with the differences, old wording, a second copy that differs, forbidden phrases, text without approval.
- **Text input** by paste, text file, Word document or API. Hyphens at line ends and look-alike characters from PDF files do not disturb.
- **Visual points** for what a text comparison cannot see, such as letter height in mm or a symbol.
- **Review** by another person, with accepted findings and, if you allow it, waivers with a reference.
- **Out of date**: when wording, languages or product data change, every approved artwork that is affected is listed.
- **Numbers between languages**: a note appears when the valid language versions of a statement contain different numbers.
- **Quick comparison** that stores nothing, reports, CSV import and export.

## How it works

1. Add the markets with their languages.
2. Enter or import the approved wording. Another person approves each text, now or from a later date.
3. Add a specification for each product and market, and choose its statements.
4. Add an artwork and paste the text of its print file.
5. Correct the label and enter the new text, until nothing is open. Findings that are no mistake are accepted with a reason. If the text comes back in the next version, the reason is filled in again.
6. Send the text to review. Another person approves it. The approval before it is superseded.

## Rules and formulas

- The comparison is done with words. The place on the label with the fewest differences is found with the edit distance: a missing, an added and a replaced word count 1 each.
- Similarity = 1 − differing words ÷ approved words. From the limit in the rules (60 % at the start) a text is “changed”, below it the statement is “missing”.
- Never counted: line breaks, spaces, hyphens at line ends, kinds of quotation marks and dashes, invisible characters.
- Always counted: numbers with their decimal separator, %, °, <, >, ± and other symbols. In the first kind of comparison, upper and lower case and punctuation do not count.
- Mandatory statements and blocking phrases block. Optional statements may be absent, but not be changed: that is a finding to accept or correct.
- A forbidden phrase inside exactly approved wording is not reported.
- Unknown text is reported from 3 words. This is a setting.
- Before the review and before the approval the comparison is repeated. If its result is different, the step is refused.
- The person who entered or submitted a text cannot approve it, and the person who entered it cannot accept its findings.

## Your wording, your responsibility

The program contains **no legal texts**. You enter the wording and its source. Verify it in the regulation of the market and product, for example Regulation (EU) No 1169/2011 for food, Regulation (EC) No 1272/2008 for chemicals, or your marketing authorisation for medicines. A label without findings agrees with your library. That does not mean that it complies with the law.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8092 and enter the setup code printed in the terminal. You need at least two users with the regulatory role, because nobody can approve their own wording.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8092` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Artworks | `/artworks` | Viewer |
| Quick comparison | `/try` | Viewer |
| Specifications | `/specs` | Viewer |
| Approved wording | `/statements` | Viewer |
| Forbidden phrases | `/phrases` | Viewer |
| Markets | `/markets` | Viewer |
| Reports | `/reports` | Viewer |
| Rules | `/settings` | Regulatory affairs |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Viewer | see everything except the rules, and use the quick comparison |
| Artwork and labelling | also artworks, texts, visual points, send to review |
| Regulatory affairs | also wording, phrases, markets, specifications, accept findings, approve, rules |
| Administrator | also users, API tokens, audit trail, backup |

## API

Create a token under API tokens.

    TOKEN=...
    BASE=http://127.0.0.1:8092/api/v1

    # compare without storing, for example from an artwork system
    curl -X POST $BASE/compare -H "Authorization: Bearer $TOKEN" \
      -d '{"product":"MAG-400","market":"GB","text":"Store below 25 °C."}'

    # store a new text version of an artwork (operator token)
    curl -X POST $BASE/artworks/CART-100/texts -H "Authorization: Bearer $TOKEN" \
      -d '{"text":"...","change":"New dose"}'

    # approved text, and whether it must be checked again
    curl $BASE/artworks/CART-100 -H "Authorization: Bearer $TOKEN"

    # approved wording for a new artwork, with the product data filled in
    curl $BASE/specs/MAG-400/GB -H "Authorization: Bearer $TOKEN"

Look at `blocking`: 0 means that no mandatory statement is missing or changed. An error has status 401, 403, 404 or 422 and a JSON body with `error`.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/specs/{product}/{market}` | Viewer |
| POST | `/api/v1/compare` | Viewer |
| GET | `/api/v1/artworks` | Viewer |
| GET | `/api/v1/artworks/{code}` | Viewer |
| POST | `/api/v1/artworks/{code}/texts` | Artwork and labelling |
<!-- /endpoints -->

## Limits

- No reading of PDF files or pictures, and no text recognition. Copy the text from the print file. Text in outlines cannot be copied.
- Layout, letter size, colours, symbols and barcodes are not measured. Use visual points for them.
- Text in columns can be copied in the wrong order. Then statements are reported as changed or missing although they are printed correctly.
- The program does not understand meaning and does not translate. It cannot tell whether two language versions say the same.
- From a Word document only the main text is read, without headers, footers, footnotes and tracked deletions.
- A label text can have up to 60,000 characters.
- One company in one installation. No electronic signature with legal effect.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
