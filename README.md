# Consumer Survey App

Collects product feedback in the field: interviewers ask people in a shop or at an event, or people answer on a public page. For consumer brands that want to know whether a product is liked, what is wrong with it, and who would buy it.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms, public page and API with test data; saving interviews without a connection was tried in a desktop browser. It has not been used in production: try it with a small survey first.

## Features

- **Ten question types**: lists, 9-point liking, rating, agreement, purchase intent, just about right, 0 to 10 recommendation, numbers and free text.
- **Conditions**: ask a question only after certain answers to an earlier one.
- **Target group and quotas**: end the survey for people outside the group, and stop a group when it has enough answers.
- **Blind samples** with codes. The next interview gets the code with the fewest answers. Interviewers do not see what a code means.
- **Interviews on the phone** that wait on the device while there is no connection.
- **Public page** without sign-in, with a limit per internet connection.
- **Results** at once: shares, means, net promoter score, comparison of samples, filters, and a table of two questions.
- **What to change**: how much liking is lost among people who find the product too sweet, too small or too loud.
- **Quality signs**: very fast interviews and answers that are all the same.
- **No personal data unless you ask for it**, and a code with which every person can see and erase the answers.
- **CSV export** and a JSON API.

## How it works

1. A researcher makes a survey, adds questions and looks at the preview.
2. After opening, the questions are fixed, so that all people answer the same. A copy can be changed again.
3. Interviewers choose the place, ask the questions and save. Or people open the public page.
4. The results change with every answer. Answers that do not count can be taken out with a reason.
5. The researcher closes the survey, exports the answers and erases them when they are not needed any more.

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

Open http://127.0.0.1:8140 and enter the setup code printed in the terminal.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8140` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

Phones and the public page need an address that they can reach. Use HTTPS for that.

## Without a connection

The page of an interview must be open before the connection is lost. When saving fails, the interview is kept in the browser of the device, and the page is empty for the next one. It is sent when the page is open and the connection is back. A number in each interview makes sure that none is stored twice.

- Waiting interviews are readable for anybody who uses this browser. Lock the phone, and do not clear the browser data before they are sent.
- While offline, the suggested sample code stays the same. Alternate the codes yourself.
- When a survey was closed in the meantime, the server does not accept them. Open it again to send them.

## Rules and formulas

- **Top two points** = share of people who chose one of the two highest points. **Lowest two points** in the same way.
- **Net promoter score** = share of 9 and 10, minus share of 0 to 6.
- **Just about right**: points 1 and 2 are too little, 3 is right, 4 and 5 are too much. **Points lost** = mean liking of people who say right, minus mean liking of the group. It is marked when the group has at least 20% of the people and loses at least one point. It uses the first liking question of the survey.
- **Standard deviation** uses n − 1.
- **Very fast** = less than a third of the median time of the survey. **All the same** = one point on five or more rating or agreement questions. An interviewer is marked when this is true for a fifth of the complete answers. These are signs, not proof.
- A quota counts complete answers that were not taken out. The person who comes when it is full is only counted.
- Fewer than 30 answers get a warning.

## Personal data

- Name and email are asked for only when the researcher switches it on, writes the purpose, and the person ticks the box. They are kept in a separate list and erased after the number of days in the survey. The application checks this at the start and every hour.
- Answers contain no name, no address of the device and no browser data. The limit per connection counts addresses in memory only.
- Every person gets a code of 20 digits. Interviewers can look up the codes of their own interviews for 24 hours. On the page `/r` it shows the answers and erases them with the contact. A researcher can also erase one person, or all answers of a closed survey.
- With "one answer per device" the public page sets one cookie with the value 1, and says so.
- Free texts can contain personal data if people write them. Read them, and erase what does not belong there.
- After erasing, an empty record with the date, the state and the interviewer stays. Older backups still contain the data.
- The log in the terminal shows the addresses of opened pages, also of `/r/CODE`. Keep it private.

You are responsible for the information to the participants and for the rules of your country, for example about children. The texts of the application are a start, not legal advice.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Surveys | `/surveys` | Viewer |
| My interviews | `/interviews` | Interviewer |
| Interviewers | `/interviewers` | Researcher |
| Contacts | `/contacts` | Researcher |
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
| Viewer | see surveys and results |
| Interviewer | also do interviews |
| Researcher | also make surveys, see single answers and contacts, quality signs, export, erase |
| Administrator | also users, API tokens, audit trail, backup |

## API

Create a token under API tokens. Reading needs a viewer token, sending answers an interviewer token.

    TOKEN=...
    BASE=http://127.0.0.1:8140/api/v1

    curl $BASE/surveys -H "Authorization: Bearer $TOKEN"

    # questions with their ids and answer numbers
    curl $BASE/surveys/1 -H "Authorization: Bearer $TOKEN"

    # send answers, for example from a tablet at the shelf
    curl $BASE/surveys/1/responses -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
      -d '{"ref":"tablet-7-00041","place":"Store Hamburg","sample":"412","seconds":95,"answers":{"1":2,"2":8,"5":"Less sugar","8":[1,3]}}'

    curl "$BASE/surveys/1/results?sample=412" -H "Authorization: Bearer $TOKEN"

`ref` is your own number. When the same `ref` is sent again, nothing new is stored. The API takes no names or emails.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/surveys` | Viewer |
| GET | `/api/v1/surveys/{id}` | Viewer |
| GET | `/api/v1/surveys/{id}/results` | Viewer |
| POST | `/api/v1/surveys/{id}/responses` | Interviewer |
<!-- /endpoints -->

## Limits

- No test of significance and no weighting. The export has all answers for a statistics program.
- The public page cannot prove who answers. The cookie and the limit slow down repeated answers, but do not stop somebody who tries hard. Behind a proxy, all people share one limit.
- One language per survey. Make a copy for another language.
- No pictures in questions, no invitations by email, no payment of rewards, and no drawing of QR codes.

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
