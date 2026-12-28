# kubectl-blame

`kubectl describe` tells you what a resource looks like now. This
tells you who touched it last, when, and whether it was GitOps or
someone with kubectl and good intentions.

![kubectl-blame demo](docs/image.gif)

```console
$ kubectl blame deploy/checkout -n prod
prod/Deployment/checkout

Last touched 30m ago by kubectl-edit (by hand, via kubectl), changed spec.replicas.

Mixed ownership — drift risk. argocd-controller owns fields here, but kubectl-edit also wrote directly (spec.replicas). The next GitOps sync will likely overwrite the hand edit, or fight it. If the change was intentional, put it in git; if it was a hotfix, expect it to disappear.

Timeline (newest first):
  WHEN              MANAGER            VIA      OP      FIELDS
  2026-12-28 17:30  kubectl-edit       kubectl  Update  spec.replicas
  2026-12-28 16:00  argocd-controller  gitops   Apply   spec.replicas, spec.template.spec.containers[name=app].image

Signals:
  - Argo CD tracking-id annotation: checkout:apps/Deployment:prod/checkout
  - generation 4 — spec has changed 3 times since creation
```

## What it can tell you

- **GitOps-managed** — Argo CD or Flux is the only writer that
  matters. Change it in git.
- **Mixed ownership — drift risk** — GitOps owns fields here, but
  kubectl also wrote directly. The next sync will likely overwrite
  the hand edit. This is the "who touched prod?" answer.
- **Hand-edited** — kubectl is the writer, no GitOps or Helm manager
  in sight.
- **Helm-managed** — changes belong in chart values, not kubectl.
- **Controller-managed** — only controllers write this object (a
  ReplicaSet, say). Blame the parent.
- **No history** — managedFields is empty, so there is nothing to
  blame. It says so plainly instead of guessing.

## Install

From source:

```console
go install github.com/Satya-jit/kubectl-blame/cmd/kubectl-blame@latest
```

Or grab a tarball from the releases page and drop `kubectl-blame`
anywhere on your `PATH`. kubectl finds plugins by name, so
`kubectl blame ...` just works after that.

A krew manifest is in the repo (`.krew.yaml`) but it is not in the
krew index yet — that comes after the first release.

## Usage

```console
kubectl blame deploy/checkout -n prod
kubectl blame deployment checkout -n prod
kubectl blame cm/settings -n prod
kubectl blame node/node-1            # cluster-scoped kinds work too
kubectl blame deploy/checkout -n prod -o json
```

Kind accepts the spellings kubectl users actually type: `deploy`,
`deployments`, `Deployment`, `deployments.apps`, plus short names
like `po`, `svc`, `cm`, `ing`, `sts`, `ds`. Flags work before or
after the resource, joined short flags included (`-nprod`).

JSON output carries a stable verdict `code` (`gitops_managed`,
`mixed_drift_risk`, `hand_edited`, `helm_managed`,
`controller_managed`, `no_history`, `unknown`) so scripts can match
on it without parsing prose.

Exit code is 0 whenever a report is produced, 1 only on error
(not found, no cluster access, bad flags).

## How it decides

Every object carries `metadata.managedFields`: which client
("manager") wrote, when, and which fields it owns. kubectl-blame
reads that, classifies managers — `argocd-controller` and
`kustomize-controller` mean GitOps, `kubectl-edit` means a human,
`helm` means Helm, `*-controller` means a controller — and checks
whether ownership is mixed. Argo CD tracking annotations, Flux
labels, Helm release annotations, and the old kubectl
last-applied-configuration annotation are shown as corroborating
signals.

Status-subresource writes are kept in the timeline but never
headline the summary. Controllers update status constantly;
"last touched by kubelet" would bury the change you asked about.

## Limits, honestly

- managedFields shows field *owners*, not values or history. It
  says `spec.replicas` is owned by kubectl-edit; it cannot tell you
  it changed from 3 to 5, or what it was last Tuesday.
- Manager names are self-reported by clients. A tool can call
  itself anything, including `argocd-controller`. Treat the verdict
  as strong evidence, not proof.
- Old entries linger. A kubectl edit from six months ago still
  shows as mixed ownership even if GitOps has long since taken the
  field back in practice — check the timestamps before panicking.
- Client-side apply (`kubectl apply` without `--server-side`)
  records one big `kubectl-client-side-apply` entry and the
  last-applied annotation; field-level detail is coarser than
  server-side apply.
- Read-only, always: one GET, no writes, no secret values read.

## Develop

```console
make build   # bin/kubectl-blame
make test
make lint    # gofmt check + go vet
```

MIT licensed.
