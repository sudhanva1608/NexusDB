# NexusDB Studio preview

This Vite + React application is an early browser client for the REST API
provided by one NexusDB node. It defaults to `http://127.0.0.1:8080`.

## Run locally

Use Node.js 20.19+ or 22.12+, and allow the dev server origin through the node's
CORS setting:

```sh
go run ./cmd/nexusdb -id node1 -listen 127.0.0.1:8080 -data-dir ./data/node1 -cors-origins http://127.0.0.1:5173
cd frontend
npm install
npm run dev
```

Open `http://127.0.0.1:5173`. Use Settings to point Studio at a different node
API. Build a static production bundle with `npm run build`; `npm run preview`
serves that bundle for local inspection.

## Current scope

- Overview samples member availability, observed leadership, key count, file bytes, operation latency and SQL rate.
- Query workspace executes statements through `POST /query` and shows returned
  rows or JSON. Each tab keeps its own result, elapsed time and error. Select
  text and press Ctrl+Enter to run a single statement from a longer draft.
  Format SQL preserves quoted values and line comments. Ctrl+Space suggests
  supported keywords, live table names and columns of the expanded table.
  History opens a recent SQL request in a fresh tab. Results support CSV export.
- Drag the horizontal divider to resize the editor. With keyboard focus on
  the divider, use Up/Down for five-percentage-point steps or Home/End for
  the bounds. Settings saves font size, line numbers and wrapping locally.
- Data Explorer lists tables from `GET /schema`. Its table view searches and
  pages through records and supports insert, update and confirmed deletion
  through `POST /records`. The native key view uses `POST /kv`.
- Cluster topology shows each configured member's sampled Raft role and indexes.
- The Raft inspector selects a cluster member and shows its protocol events,
  election history, retained log metadata, commit index and last applied
  index. Event type and time-range filters apply to the retained sample.
- Performance shows per-member workload, CPU, heap, disk, recovery and replication measurements. Select a time range and use Export CSV to save the measured buckets.
- API URL, refresh interval, and theme are stored in browser local storage.

The backend currently runs without authentication. Keep the published HTTP
ports on loopback.
