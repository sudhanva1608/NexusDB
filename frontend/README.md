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

- Overview uses live status, table count, query history, events, and Prometheus
  query counters from the configured node.
- Query workspace executes statements through `POST /query` and shows returned
  rows or JSON. It supports result CSV export.
- Data Explorer reads tables using `GET /schema` and `POST /query`.
- Raft, metrics, and events screens show the local values the API exposes,
  including commit, applied, and last log indexes.
- API URL, refresh interval, and theme are stored in browser local storage.

This preview does not provide authentication, cluster-wide monitoring,
per-peer replication health, or resource and latency histograms. The current
backend has no authentication, so keep it on loopback.
