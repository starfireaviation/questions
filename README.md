# questions

Knowledge test practice questions for Starfire Aviation's ground school, built on the FAA's
[Airman Certification Standards](https://www.faa.gov/training_testing/testing/acs) (ACS).

- **Live:** <https://api.starfireaviation.com/questions/v1/status>
- **API:** [docs/api.md](docs/api.md), with examples in curl, JavaScript, Go and Python; [OpenAPI description](internal/api/openapi.yaml)
- **Writing, reviewing and generating questions:** [docs/questions.md](docs/questions.md)
- **Deploying and operating:** [docs/deploy.md](docs/deploy.md)

```sh
# Ten private pilot questions, spread across the ACS
curl 'https://api.starfireaviation.com/questions/v1/quiz?certificate=private&count=10'

# Grade a student's choices
curl https://api.starfireaviation.com/questions/v1/grade \
  -H 'Content-Type: application/json' \
  -d '{"answers":[{"id":"PA.I.A.K1-01","choice":"C"}]}'
```

## How it works

It replaces the Java Questions service, which imported questions that students remembered from their
tests. Here every question starts from the ACS instead: it belongs to one ACS element, such as
`PA.I.A.K1`, and tests what that element says an applicant must know. A wrong answer therefore names the
ACS task to study.

```
ACS catalog (in the binary) ─┐
                             ├─> questions in memory ─> public API  :8080 ─> Traefik ─> Cloudflare
PostgreSQL ─ every 30 s ─────┘                       └> admin API   :8081 ─> kubectl port-forward only
     ^                                                      │
     └──────────── drafts, reviews, edits ──────────────────┘
                          ^
                    Claude API (optional): writes drafts, then checks each one blind
```

| Part | What it does |
|---|---|
| `internal/acs` | The ACS catalog: 8 certificates and their areas, tasks and elements |
| `internal/bank` | What a question is, its checks, the starter set, and quiz selection |
| `internal/store` | PostgreSQL, or memory for development |
| `internal/live` | Keeps questions in memory and refreshes them; the API stays up if the database goes down |
| `internal/generate` | Writes draft questions with Claude and checks them |
| `internal/api` | The public and admin APIs |
| `cmd/questions` | The server, and `questions generate` for writing drafts in bulk |

### Certificates

| Id | Certificate | ACS | Old group | Starter questions |
|---|---|---|---|---|
| `private` | Private Pilot – Airplane | FAA-S-ACS-6C | PVT | 63 |
| `instrument` | Instrument Rating – Airplane | FAA-S-ACS-8C | IFR | 11 |
| `commercial` | Commercial Pilot – Airplane | FAA-S-ACS-7B | COM |  |
| `cfi` | Flight Instructor – Airplane | FAA-S-ACS-25 | CFI |  |
| `atp` | Airline Transport Pilot – Airplane | FAA-S-ACS-11A | ATP |  |
| `remote-pilot` | Remote Pilot – sUAS | FAA-S-ACS-10B | RDP | 13 |
| `mechanic` | Aviation Mechanic | FAA-S-ACS-1 |  |  |
| `sport-cfi-helicopter` | Sport Pilot Flight Instructor – Helicopter (SFC) | FAA-S-ACS-31 |  |  |

A question is `draft`, `published` or `retired`. Only published ones are listed or put in quizzes; retired
ones can still be looked up and graded. `reviewed` says whether a person has checked it. **The starter
questions were written by an AI (Claude) and are published unreviewed**: check them before students rely on
them ([how](docs/questions.md#reviewing)).

## Running it

Needs Go 1.27.

```sh
make run       # http://localhost:8080, admin on 8081, questions in memory
make test      # unit tests
make test-db   # the same with PostgreSQL: set TEST_DATABASE_URL to an empty database
make lint      # go vet, staticcheck, govulncheck
make image     # container image
```

## Settings

All are environment variables.

| Variable | Default | |
|---|---|---|
| `ADDR` | `:8080` | Public API and `/metrics` |
| `ADMIN_ADDR` | `127.0.0.1:8081` | Admin API. It has no sign-in, so keep it on localhost |
| `DATABASE_URL` | | PostgreSQL URL. Empty keeps questions in memory and loses changes on exit |
| `REFRESH_INTERVAL` | `30s` | How often to reread the questions |
| `ANTHROPIC_API_KEY` | | Turns on question generation |
| `MODEL` | `claude-opus-5-6` | The Claude model that writes and checks questions |
| `EFFORT` | `medium` | `low`, `medium`, `high`, `xhigh` or `max` |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `LOG_FORMAT` | `json` | `json` or `text` |

## Releases

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org). release-please keeps a
release PR open; merging it tags the version and publishes
`ghcr.io/starfireaviation/questions:X.Y.Z` for arm64 and amd64. Then set `newTag` in
[deploy/k8s/kustomization.yaml](deploy/k8s/kustomization.yaml) and [apply it](docs/deploy.md).
