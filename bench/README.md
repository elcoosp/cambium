# bench/

Every performance number quoted anywhere in this repository must come from a script here and be recorded in `ledger.jsonl`:

```json
{"id":"...","commit":"...","go":"...","hardware":"...","cmd":"...","raw_path":"...","metric":"...","value":0,"ci":[0,0]}
```

The ledger is empty: no benchmarks have landed yet. The first entries will be the placement hot-path allocation and latency benchmarks (CB-P2-01, CB-P2-02).
