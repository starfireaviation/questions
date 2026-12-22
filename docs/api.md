# API

Base URL: `https://api.starfireaviation.com/questions`

The API is public, needs no key, and is read-only; grading stores nothing. Pages on any website may call it.
The machine-readable description is at
[`/openapi.yaml`](https://api.starfireaviation.com/questions/openapi.yaml).

| Endpoint | Returns |
|---|---|
| [`GET /v1/certificates`](#certificates) | Certificates, with element and question counts |
| [`GET /v1/certificates/{id}`](#certificates) | One certificate, with its areas and tasks |
| [`GET /v1/acs`](#acs) | ACS elements, filtered or searched |
| [`GET /v1/acs/{code}`](#acs) | An area, task or element, with its question ids |
| [`GET /v1/questions`](#questions) | Questions, filtered |
| [`GET /v1/questions/{id}`](#questions) | One question |
| [`GET /v1/questions/{id}/answers`](#questions) | Its answers, the correct one, and why |
| [`GET /v1/quiz`](#quiz) | Random questions, spread across the ACS |
| [`POST /v1/grade`](#grade) | A graded quiz, with the tasks to study |
| `GET /v1/status` | Version and question counts |
| `GET /healthz` | `{"status":"ok"}` |

## Conventions

**ACS codes** have up to four parts: `PA.I` is an area, `PA.I.C` a task, `PA.I.C.K2` an element, and
`PA.I.C.K2a` a part of that element. `K` is knowledge, `R` risk management, `S` skill. Codes and ids are
accepted in any case.

**Filters**, the same wherever they appear:

| Parameter | Example | Matches |
|---|---|---|
| `certificate` | `private` | One certificate. Old group abbreviations (`PVT`, `IFR`, ...) work too |
| `acs` | `PA.I,PA.III.A` | Anything at or below these codes |
| `type` | `K,R` | Element types |
| `reviewed` | `true` | Questions a person has (or, with `false`, hasn't) checked |

**Paging:** `limit` (default 50, at most 500) and `offset`. `total` counts every match.

**Errors** are `{"error": "..."}`, with the reason in words. An unknown parameter is an error, so a
misspelled filter is never ignored.

| Status | Meaning |
|---|---|
| 400 | A parameter or the body is wrong |
| 404 | No such certificate, code or question, or no questions for that quiz yet |
| 413, 415 | The body is over 64 KB, or isn't sent as `application/json` |
| 429 | Too many requests: over 50 in 10 seconds from one address. Wait 10 seconds |
| 503 | Still starting: try again in a few seconds |

**Rate limit:** Cloudflare allows 50 requests in 10 seconds from one IP address, counted across every service
on `api.starfireaviation.com`. A classroom behind one connection shares it, so fetch a quiz once and grade it
with one request, not one per question. A 429 comes from Cloudflare and isn't JSON.

**Caching:** responses that can be cached have an `ETag` and `Cache-Control`. Send the `ETag` back in
`If-None-Match` to get an empty 304 when nothing has changed. Questions may be a minute old.

## Certificates

```sh
curl https://api.starfireaviation.com/questions/v1/certificates
```
```json
{
  "certificates": [
    {
      "id": "private",
      "abbr": "PVT",
      "name": "Private Pilot – Airplane",
      "document": "FAA-S-ACS-6C",
      "elements": 1174,
      "questions": 63
    }
  ]
}
```

`/v1/certificates/private` adds `areas`; each has a `code`, `title`, `questions` and `tasks`, and each task a
`code`, `title`, `references`, `elements` and `questions`. It is enough to build a topic menu.

## ACS

```sh
# Knowledge elements in Private's Preflight Preparation that mention fuel
curl 'https://api.starfireaviation.com/questions/v1/acs?certificate=private&acs=PA.I&type=K&q=fuel'

# One element
curl https://api.starfireaviation.com/questions/v1/acs/PA.I.A.K1
```
```json
{
  "level": "element",
  "code": "PA.I.A.K1",
  "type": "K",
  "text": "Certification requirements, recent flight experience, and recordkeeping.",
  "certificates": ["private"],
  "area": {"code": "PA.I", "title": "Preflight Preparation"},
  "task": {
    "code": "PA.I.A",
    "title": "Pilot Qualifications",
    "references": "14 CFR parts 61, 68, 91; AC 68-1; FAA-H-8083-2, FAA-H-8083-3, FAA-H-8083-25"
  },
  "questions": ["PA.I.A.K1-01", "PA.I.A.K1-02"]
}
```

`level` is `area`, `task` or `element`. An area has `tasks`; a task has `area` and `elements`.

## Questions

```sh
curl 'https://api.starfireaviation.com/questions/v1/questions?certificate=private&acs=PA.I.H&limit=1'
```
```json
{
  "limit": 1,
  "offset": 0,
  "questions": [
    {
      "id": "PA.I.H.K1a-01",
      "acsCode": "PA.I.H.K1a",
      "type": "K",
      "task": "Human Factors",
      "certificates": [
        "private"
      ],
      "text": "Why is hypoxia especially dangerous to a pilot flying alone?",
      "choices": [
        {
          "choice": "A",
          "text": "Its symptoms are so painful that they distract from flying"
        },
        {
          "choice": "B",
          "text": "Judgment fades and a feeling of well-being can hide the symptoms"
        },
        {
          "choice": "C",
          "text": "It only appears after landing, when the pilot relaxes"
        }
      ],
      "reviewed": false
    }
  ],
  "total": 7
}
```

The correct answer is left out unless you ask for it, with `answers=true` or at `/answers`:

```sh
curl https://api.starfireaviation.com/questions/v1/questions/PA.I.A.K1-01/answers
```
```json
{
  "id": "PA.I.A.K1-01",
  "answers": [
    {
      "choice": "A",
      "text": "Three takeoffs and three landings to a full stop within the preceding 60 days in any airplane",
      "correct": false
    },
    {
      "choice": "B",
      "text": "Three hours of flight time within the preceding 90 days in the same make and model",
      "correct": false
    },
    {
      "choice": "C",
      "text": "Three takeoffs and three landings within the preceding 90 days in the same category and class",
      "correct": true
    }
  ],
  "correctChoice": "C",
  "explanation": "Day passenger currency is three takeoffs and three landings within the preceding 90 days in the same category, class and, if a type rating is required, type. Full-stop landings are only required for tailwheel airplanes and for night currency.",
  "reference": "14 CFR 61.57(a)"
}
```

This is for practice, not for examinations: anyone can ask for the answers.

## Quiz

`GET /v1/quiz` takes the filters above, `count` (default 10, at most 100) and `seed`. It draws one question
from each ACS task in turn, so a task with many questions doesn't crowd out the others.

```sh
# A 10-question private pilot quiz
curl 'https://api.starfireaviation.com/questions/v1/quiz?certificate=private&count=10'

# Preflight only, and the same quiz for the whole class
curl 'https://api.starfireaviation.com/questions/v1/quiz?certificate=private&acs=PA.I&count=5&seed=2026'
```
```json
{"seed": 2026, "count": 5, "questions": [{"id": "...", "text": "...", "choices": []}]}
```

The questions have the form shown above, without answers. The same `seed` and filters give the same quiz
until the question bank changes; without a seed, the one used is in the response. `count` in the response is
smaller than asked for when there aren't enough questions.

## Grade

Send up to 200 answers. Use `""` for a question left blank.

```sh
curl https://api.starfireaviation.com/questions/v1/grade \
  -H 'Content-Type: application/json' \
  -d '{"answers":[{"id":"PA.I.A.K1-01","choice":"C"},{"id":"PA.I.A.K1-02","choice":"B"}]}'
```
```json
{
  "correct": 1,
  "passed": false,
  "percent": 50,
  "results": [
    {
      "id": "PA.I.A.K1-01",
      "acsCode": "PA.I.A.K1",
      "choice": "C",
      "correct": true,
      "correctChoice": "C",
      "explanation": "Day passenger currency is three takeoffs and three landings within the preceding 90 days in the same category, class and, if a type rating is required, type. Full-stop landings are only required for tailwheel airplanes and for night currency.",
      "reference": "14 CFR 61.57(a)"
    },
    {
      "id": "PA.I.A.K1-02",
      "acsCode": "PA.I.A.K1",
      "choice": "B",
      "correct": false,
      "correctChoice": "A",
      "explanation": "A flight review is good until the end of the 24th calendar month after the month it was completed in, so the day of the month doesn't matter.",
      "reference": "14 CFR 61.56(c)"
    }
  ],
  "total": 2,
  "weakTasks": [
    {
      "code": "PA.I.A",
      "title": "Pilot Qualifications",
      "missed": 1,
      "asked": 2
    }
  ]
}
```

`passed` is true from 70%, the FAA's passing score. `weakTasks` lists the ACS tasks with a wrong answer, most
missed first: use the codes in `acs=` for a follow-up quiz.

## Usage examples

### JavaScript: a quiz, then what to study

```js
const API = "https://api.starfireaviation.com/questions/v1";

async function call(path, options) {
  const res = await fetch(API + path, options);
  const body = await res.json();
  if (!res.ok) throw new Error(body.error);
  return body;
}

const quiz = await call("/quiz?certificate=private&count=10");
const answers = quiz.questions.map(q => ({ id: q.id, choice: ask(q) })); // ask() shows q.text and q.choices

const result = await call("/grade", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ answers }),
});
console.log(`${result.percent}%`, result.passed ? "passed" : "not yet");

const codes = result.weakTasks.map(t => t.code).join(",");
if (codes) {
  const again = await call(`/quiz?certificate=private&acs=${codes}`);
}
```

### Go: every question about a task

```go
var page struct {
	Total     int `json:"total"`
	Questions []struct {
		ID, Text, CorrectChoice, Explanation, Reference string
	} `json:"questions"`
}
res, err := http.Get("https://api.starfireaviation.com/questions/v1/questions?acs=PA.I.C&answers=true&limit=500")
if err != nil {
	return err
}
defer res.Body.Close()
if res.StatusCode != http.StatusOK {
	return fmt.Errorf("questions: %s", res.Status)
}
if err := json.NewDecoder(res.Body).Decode(&page); err != nil {
	return err
}
```

### Python: how many questions each area has

```python
import json, urllib.request

url = "https://api.starfireaviation.com/questions/v1/certificates/private"
req = urllib.request.Request(url, headers={"User-Agent": "groundschool/1.0"})
with urllib.request.urlopen(req) as r:
    for area in json.load(r)["areas"]:
        print(area["code"], area["title"], area["questions"])
```

## Moving from the Java service

| Java Questions service | Here |
|---|---|
| `/api/questions?groupAbbr=PVT` | `/v1/questions?certificate=PVT` (whole questions, not only ids) |
| `/api/questions?acs=...` | `/v1/questions?acs=...` |
| `/api/questions/{id}` | `/v1/questions/{id}`; ids are now text such as `PA.I.A.K1-01` |
| `/api/questions/{id}/answers`, `/api/answers/{id}` | `/v1/questions/{id}/answers` |
| `/api/questions/{id}/acs` | `acsCode` in the question; `/v1/acs/{code}` |
| `/api/questions/{groupAbbr}/acs`, `/api/acs` | `/v1/acs?certificate=...` |
| `/api/questions/{groupAbbr}/chapters`, `chapter=`, `lsc=` | ACS areas and tasks: `/v1/certificates/{id}` and `acs=` |
| `/api/groups/{id}` | `/v1/certificates/{id}` |
| `/api/questions/{id}/images` | None: questions can be answered from their text |
| Stored quizzes | `/v1/quiz?seed=...` and `/v1/grade`; nothing about students is stored |

Old question ids and texts were not carried over.

## Admin API

It has no sign-in and no public route. Open it with a port-forward, which needs access to the cluster:

```sh
kubectl -n questions port-forward deploy/questions 8081:8081
```

| Endpoint, at `http://localhost:8081` | Does |
|---|---|
| `GET /admin/v1/questions` | Lists questions of any `status` (`draft`, `published`, `retired`); takes the filters above |
| `GET /admin/v1/questions/{id}` | One question with its answers |
| `POST /admin/v1/questions` | Creates a draft |
| `PUT /admin/v1/questions/{id}` | Rewrites a question and clears its review |
| `POST /admin/v1/questions/{id}/publish` | `{"reviewedBy":"..."}`: publishes it as reviewed |
| `POST /admin/v1/questions/{id}/retire` | Takes it out of lists and quizzes |
| `POST /admin/v1/generate` | `{"code":"PA.I.C.K2a","count":2}`: writes up to 5 drafts with Claude |
| `GET /admin/v1/coverage?certificate=private` | Elements with and without questions, by task |
| `GET /admin/v1/export` | Every question, as a backup |
| `POST /admin/v1/import` | Puts an export back: adds and overwrites, never deletes |

[questions.md](questions.md) shows them in use.
