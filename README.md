<p align="center"><img src="web/static/icon.svg" width="72" alt="Equerry logo"></p>
<h1 align="center">Equerry: Martin AI alternative in Go</h1>
<p align="center">A self-hosted AI chief of staff for calendars, meeting briefs, promises and reminders, by web, email and Telegram.<br>Full source code: public site, user panel, team roles, billing, support desk and admin.</p>

![A day with a clash, a way that takes too long and the brief for the next meeting](docs/screenshots/day.jpg)

## What it does

Equerry knows who you meet, what you agreed last time and what is still open. It belongs to one person: colleagues in the same workspace each have their own.

- **Your day from any calendar**: read iCalendar addresses (Google, Outlook, iCloud, Nextcloud and others) or .ics files, with time zones, daylight saving, repeating events, moved and cancelled dates
- **Warnings**: meetings that clash, a way that takes longer than the gap, hours without a break, and when to leave
- **A brief before each meeting**: who comes, your notes from last time, open promises on both sides and a checklist for this kind of meeting
- **Promises**: Equerry finds sentences like "I will send it by Friday" in notes and forwarded messages. Each one waits for your yes before it counts
- **Reminders and a daily brief** at your time, on the web, by email or through your own Telegram bot, sent once even when the server restarts
- **Reply drafts** that you read, change and send yourself. Nothing goes out without your click
- **Talk** by text, or by voice in the browser: "When am I free on Thursday?", "I promised Ada to call by noon", "Brief me for the roof meeting"
- **Your data**: download everything as JSON or remove it. Owners and administrators cannot open it in the app

## With and without a language model

| | Without a model | With a model |
| --- | --- | --- |
| Calendars, warnings, briefs, reminders | Yes | Yes |
| Promises in texts | English phrases, by rules | Also a second look on request; every result must quote the text |
| Talk | About 20 kinds of English sentences; anything else gets an honest "I did not understand" | Free questions about your own records |
| Reply drafts | A simple letter with your words and the promises | A written reply |

The model can look things up, set a reminder, keep a note and suggest a promise. It has no tool that sends anything or changes an outside calendar.

## Screenshots

| Brief before a meeting | Talk |
| --- | --- |
| ![Brief with people, open promises and last notes](docs/screenshots/brief.jpg) | ![Questions answered without a language model](docs/screenshots/talk.jpg) |

| Promises to confirm | Connections |
| --- | --- |
| ![Possible promises with their sentences](docs/screenshots/confirm.jpg) | ![Calendars, Telegram and private address](docs/screenshots/connections.jpg) |

| Public site | Mobile |
| --- | --- |
| ![Home page](docs/screenshots/home.jpg) | <img src="docs/screenshots/mobile.jpg" width="260" alt="The day on a phone"> |

## Connections

- **Calendar**: paste the address under **Connections**. It is stored encrypted, never shown again and read every 15 minutes. Files are limited to 3 MB, and private network addresses are blocked unless you allow them.
- **Forwarded messages**: every person has a private address that takes a form or JSON. Point a mail service such as Mailgun or Postmark, an automation or a script at it. You can also paste messages.
- **Telegram**: create a bot with @BotFather and paste its token. Only your linked chat is answered. Telegram needs a public HTTPS address in `BASE_URL`.
- **Email**: set the `SMTP_` values in `.env` to get briefs by mail and to send replies.

## API example

```bash
curl -X POST http://127.0.0.1:8080/api/v1/papers \
  -H "Authorization: Bearer $API_KEY" \
  -d '{"from": "Ada Hall <ada@example.com>", "title": "Plan", "text": "I will send the plan by Friday."}'

curl http://127.0.0.1:8080/api/v1/day -H "Authorization: Bearer $API_KEY"
```

A key reads and writes the records of the person who made it. More is on the `/docs` page of your installation.

## Business features in every workspace

| Area | What is included |
| --- | --- |
| Public site | Home, features, pricing, about, FAQ, blog, contact, status, API docs, terms, privacy, sitemap |
| Accounts | Sign-up, sign-in, password reset, device list, rate limits |
| Teams | Several workspaces per user, email invitations, seat limits |
| Billing | Plans with enforced limits, invoices, manual payment approval, Stripe Checkout with signed webhooks |
| Support | Ticket threads between customers and staff |
| API | REST API, scoped keys (read-only or read and write), 120 requests a minute per key |
| Data | Search, filters and CSV export in every module |
| Administration | Users, workspaces, invoices, support desk, messages, blog, email log, audit log, settings |
| Live updates | Notifications over server-sent events |

## Roles

| Role | Access |
| --- | --- |
| Owner | Everything in the workspace, including plan and payments |
| Manager | Team, API keys, model connection, activity log, places and meeting guides |
| Editor | Change shared places and meeting guides |
| Viewer | Read shared places and meeting guides |
| Support (platform) | Users and workspaces (read), tickets, contact messages |
| Administrator (platform) | The whole installation |

Every member, whatever the role, has a private assistant. Nobody else can open another person's meetings, people, papers, promises or talks in the app.

## Quick start

You need Go 1.27 or newer, or Docker.

```bash
git clone https://github.com/imranbru99/martin-ai-alternative-source-code.git
cd martin-ai-alternative-source-code
go run . -demo
```

Open http://127.0.0.1:8080 and sign in with `owner@demo.test` and `demo-pass-2026`. The same password works for `admin@`, `support@`, `manager@`, `editor@` and `viewer@demo.test`. The `-demo` flag is for local testing only.

### Production

```bash
cp .env.example .env
# set BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD in .env
docker compose up -d --build
```

Put a reverse proxy with HTTPS in front of port 8080 and set `TRUST_PROXY=true` in `.env`, so that limits count each visitor and not the proxy. The proxy has to add the visitor's address to `X-Forwarded-For`, and port 8080 should be reachable only through it. Back up the `data` volume: it holds the database and the encryption key.

## Connecting a language model

A model is optional. Any endpoint that follows the OpenAI chat format works, including OpenRouter, Groq, vLLM, LM Studio and Ollama. For free questions the model should support tool calls.

Set it for the whole server with `LLM_BASE_URL`, `LLM_API_KEY` and `LLM_MODEL`, or per workspace under **Settings**. Keys are stored encrypted with AES-GCM.

To let workspaces use a model on a private address, set `ALLOW_PRIVATE_NETWORK=true`. It is off by default so that users cannot reach your internal network.

## Technology

- Go with the standard library HTTP server, router and templates
- SQLite in WAL mode through a pure Go driver, so there is no CGO and no separate database
- Server-rendered pages with a small amount of plain JavaScript, no front-end build step
- One binary with every template and asset embedded
- PBKDF2 password hashing, cross-origin request protection, content security policy, private-address blocking for outgoing requests

```
main.go              start-up and shutdown
internal/platform    accounts, roles, billing, support, administration, module engine
internal/agent       model client and network safety
internal/ics         calendar files: zones, repetition, exceptions
internal/app         product modules
web                  templates, styles, scripts
```

Run the checks with `go vet ./... && go test ./...`.

## Known limits

- The rules for promises, dates and commands understand English only. They miss some promises and find some sentences that are none, which is why each one asks for your yes.
- Outside calendars are read, never changed. Meetings you add here stay here.
- There is no mailbox login. Messages arrive by forwarding, by your private address or by pasting.
- Travel times are the minutes you enter for a place. There is no traffic or map service.
- Calendar rules that repeat by hour, week number or day of the year are not supported. The app says so and shows the first date.
- Telegram, email and the language model were tested with local stand-ins, not with the real services. Voice input was not tested with a real microphone.
- When a mail server or Telegram does not answer in time, a message is not sent again, because it may have arrived. The note on the web always stays.
- When a member leaves a workspace, their records stay in the database until they are removed there.
- One server process per database. SQLite suits small and medium teams, not multi-server clusters.
- Paid plans last one month and are renewed by a new payment. There is no automatic card renewal.
- The Docker files are provided as a starting point and were not run in the release checks.
- Stripe and email need your own accounts and keys. Test them with your credentials before launch.
- The terms and privacy pages are templates and need legal review.

## License

[MIT](LICENSE)

Equerry is an independent project with its own code and design. It is not affiliated with, endorsed by or derived from Martin or the company behind it. That name is used only to describe the kind of software this is an alternative to.

## Contact

Built and maintained by **Imran Ahmed**. For custom development, installation, integrations or a tailored version of this project:

- Contact: https://imrandev.bd/contact
- Website: https://imrandev.bd
- GitHub: https://github.com/imranbru99
