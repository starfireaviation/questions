# Writing, reviewing and generating questions

These steps use the [admin API](api.md#admin-api). Open it first, and leave it running:

```sh
kubectl -n questions port-forward deploy/questions 8081:8081
```
```sh
A=http://localhost:8081/admin/v1
```

A change shows at once on the replica that made it, and within 30 seconds on the other.

## What makes a good question

- It belongs to the most specific ACS element it tests: `PA.I.C.K2a`, not `PA.I.C.K2`.
- It can be answered from its text, without a chart, figure or supplement.
- It has three choices of similar length. One is clearly correct; the others are mistakes a student makes.
- The explanation says why. It doesn't mention letters: the service puts the choices in order.
- The reference is precise and checked: `14 CFR 91.155(a)`, `AIM 7-1`, `FAA-H-8083-25`.

## Reviewing

The starter questions are published but unreviewed. List them:

```sh
curl -s "$A/questions?status=published&reviewed=false&acs=PA.I.A"
```

Check one against its reference, then either approve it, fix it and approve it, or retire it:

```sh
curl -s -X POST -H 'Content-Type: application/json' -d '{"reviewedBy":"Your name"}' \
  $A/questions/PA.I.A.K1-01/publish

curl -s -X POST $A/questions/PA.I.A.K1-01/retire
```

`reviewedBy` is stored but not shown by the public API, which only says `"reviewed": true`. To use only
reviewed questions in a quiz, add `reviewed=true`.

## Writing one

```sh
curl -s -H 'Content-Type: application/json' $A/questions -d '{
  "acsCode": "PA.I.E.K4",
  "text": "What visibility must be reported on the ground to take off under special VFR in an airplane?",
  "correct": "1 statute mile",
  "wrong": ["3 statute miles", "None, if clear of clouds"],
  "explanation": "Special VFR allows an airplane to take off or land with 1 statute mile ground visibility.",
  "reference": "14 CFR 91.157(c)"
}'
```

It is stored as a draft and the response has its id. Publish it as above. To correct a question, send the
whole of it with `PUT $A/questions/{id}`; that clears its review, so publish it again.

A starter question you edit, review or retire stays as you left it when a new version of the service brings
other starter questions.

## Generating drafts

This needs a Claude API key in the cluster ([how](deploy.md#turning-on-generation)), and each question costs
two API requests.

For each question, Claude gets the element, its task, the task's FAA references and the questions the element
already has. A second request then answers the question without being told which choice is meant to be
correct. If the two disagree, or the second finds the question ambiguous, it is thrown away. What is left is
a **draft**: that check catches many mistakes, not all, so nothing generated is published until a person
approves it.

```sh
# What is missing
curl -s "$A/coverage?certificate=private"

# Two drafts for one element
curl -s -H 'Content-Type: application/json' -d '{"code":"PA.I.C.K2a","count":2}' $A/generate

# Read them
curl -s "$A/questions?status=draft"
```

In bulk, inside a pod. It skips elements that already have `-count` questions, so running it again carries on:

```sh
# See what it would do, then do it, ten elements at a time
kubectl -n questions exec deploy/questions -- /questions generate -certificate instrument -dry-run
kubectl -n questions exec deploy/questions -- /questions generate -certificate instrument -limit 10
```

| Flag | Default | |
|---|---|---|
| `-certificate` | | Required |
| `-acs` | everything | Only these codes and what is below them |
| `-type` | `K,R` | Element types |
| `-count` | 1 | How many questions each element should have |
| `-limit` | 10 | Stop after this many elements |
| `-dry-run` | | List the elements only |

If a safety check declines a request, the API's server-side fallback lets another Claude model answer it. The
default model, Claude Opus 5.6, isn't available to organizations with zero data retention.

## Updating the ACS

The FAA documents' indexes are in `internal/acs/data`, one file per certificate. When the FAA revises one,
replace its file and run `make test`. Starter questions for a code that no longer exists fail the tests. For
questions in the database, the service leaves them out and logs their ids; retire them or write new ones.
