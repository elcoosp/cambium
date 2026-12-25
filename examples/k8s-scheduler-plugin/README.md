# Kubernetes-style scheduler plugin example

A small, runnable wrapper that drives Cambium's public placement API from a
scheduler plugin shape:

- `Filter(pod, nodes)` keeps the nodes that can admit the pod, using the
  placement result (`model.UnassignedHost`) as its feasibility gate.
- `Score(pod, nodes)` returns a 0-100 score per node computed from the
  placement cost breakdown (`placement.Placer.Explain`).
- `Schedule(pods, nodes)` places a whole batch in one
  `placement.Placer.Place` call so in-flight layer transfers and reserved
  demand are shared across sibling pods.

Run the example and its test from the repository root:

```bash
go test -v ./examples/k8s-scheduler-plugin
```
