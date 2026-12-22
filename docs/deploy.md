# Deploying and operating

The service runs on the k3s cluster in namespace `questions`:

| Piece | |
|---|---|
| `deploy/questions` | 2 replicas, about 25 MB each |
| `cluster/questions-db` | PostgreSQL through CloudNativePG: 2 instances on the storage nodes, 5 Gi each |
| `ingress/questions` | `/questions` on `api.starfireaviation.com`, through the existing Cloudflare tunnel |
| Network policies | Only the app, its replica and the operator reach the database. Nothing reaches the admin port except `kubectl port-forward` |

It needs the CloudNativePG operator, Traefik (k3s's own) and the `local-path` storage class, which the cluster
has. No DNS or tunnel change is needed: the hostname is already routed. Cloudflare's rate limit for the
hostname covers this service too; its cache rule names only `/weather/v1/`, so requests here always reach the
cluster, which is fine at this size.

## Deploying

```sh
kubectl apply -k deploy/k8s
kubectl -n questions rollout status deploy/questions
curl https://api.starfireaviation.com/questions/v1/status
```

The first time, the database takes a minute or two and the pods wait for it. The service creates its own
table and starter questions.

To update, set `newTag` in `deploy/k8s/kustomization.yaml` to the new release, then apply. To go back, apply
the earlier tag: `kubectl -n questions rollout undo deploy/questions` does it in a hurry.

After changing only `config.yaml`, restart: `kubectl -n questions rollout restart deploy/questions`.

## Turning on generation

Create a key at <https://platform.claude.com>, set a spend limit on its workspace, then store it. This reads
the key without showing it or leaving it in the shell's history:

```sh
read -rs KEY && printf %s "$KEY" | kubectl -n questions create secret generic questions-anthropic --from-file=api-key=/dev/stdin; unset KEY
kubectl -n questions rollout restart deploy/questions
```

To turn it off: `kubectl -n questions delete secret questions-anthropic`, then restart.

## Backup and restore

Two database instances protect against losing a node, not against a mistake. Export after a round of
reviewing, with the port-forward from [questions.md](questions.md) open:

```sh
curl -s http://localhost:8081/admin/v1/export > questions-$(date +%F).json

curl -s -H 'Content-Type: application/json' --data-binary @questions-2026-12-22.json \
  http://localhost:8081/admin/v1/import
```

An import adds and overwrites; it doesn't delete.

## Watching it

`/metrics` on port 8080, inside the cluster only, in the Prometheus format:

| Metric | |
|---|---|
| `questions_http_requests_total{route,code}` | Requests |
| `questions_graded_total{result}` | Answers graded: `correct` or `wrong` |
| `questions_bank_questions{status,reviewed}` | Questions held |
| `questions_bank_age_seconds` | Time since the questions were last read; over 120 means the database can't be reached |
| `questions_generated_total{result}` | Questions generated through the admin API: `kept` or `rejected` |

## When something is wrong

| Symptom | Look at |
|---|---|
| Pods don't become ready after the first apply | `kubectl -n questions get cluster,pods`: the database may still be starting. The pods log `waiting for the database`; once or twice per start is normal, while k3s applies its network rules |
| `can't read the questions; serving the last ones read` | The database is down. Reading and grading still work; changes don't. `kubectl -n questions describe cluster questions-db` |
| `questions left out: their ACS code is not in the catalog` | An ACS revision removed the code. See [Updating the ACS](questions.md#updating-the-acs) |
| 404 at `api.starfireaviation.com/questions` | `kubectl -n questions get ingress,middleware` |
| `generation is off` | The secret `questions-anthropic` is missing, or the pods haven't restarted since it was made |
