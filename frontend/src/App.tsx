import { dialect, registerDialect, registerSuggestions } from './sqlLanguage'
import EditorSplitter, { clampSplit } from './EditorSplitter'
import TableExplorer from './TableExplorer'
import Topology from './Topology'
import NativeKeys from './NativeKeys'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import Editor, { loader, type OnMount } from '@monaco-editor/react'
import {
  Activity, AlertCircle, ArrowDown, ArrowUpRight, Check, ChevronDown,
  CircleHelp, Clock3, Command, Database, Download, ExternalLink, FileCode2,
  Gauge, GitBranch, HardDrive, History, LoaderCircle, LockKeyhole, Moon,
  Play, Plus, RefreshCw, Search, Settings2, ShieldCheck, Table2, Terminal,
  Wifi, WifiOff, X,
} from 'lucide-react'

loader.config({ paths: { vs: '/vendor/monaco/vs' } })

type Page = 'topology' | 'overview' | 'query' | 'data' | 'consensus' | 'metrics' | 'events' | 'settings'
type NodeStatus = {
  node_id: string; state: string; listen_address: string; data_dir: string
  consensus: string; raft_role?: string; raft_term?: number; raft_voted_for?: string
  raft_leader_id?: string; raft_peer_count?: number; raft_commit_index?: number
  raft_last_log_index?: number; raft_last_applied?: number
}
type QueryResult = { columns: string[]; rows: unknown[][]; rows_affected: number; consensus?: {node: string; term: number; commit_index: number; applied_index: number} }
type QueryRecord = { at: string; query: string; duration_ns: number; rows_affected: number; error?: string }
type EventRecord = { at: string; type: string; message: string }
type Metrics = { queries: number; errors: number; durationSeconds: number }
type Tab = { id: number; name: string; value: string; running?: boolean; error?: string; result?: QueryResult; duration?: number; mode?: 'table' | 'json' }
type EditorPrefs = { font: number; wrap: boolean; numbers: boolean }
type Theme = 'dark' | 'light'

const defaultAPI = import.meta.env.VITE_NODE_API === '/api' ? window.location.origin + '/api' : 'http://127.0.0.1:8080'
const defaultQuery = 'SHOW TABLES;'

async function apiRequest<T>(base: string, path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`${base.replace(/\/$/, '')}${path}`, init)
  const body = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(body.error || `${response.status} ${response.statusText}`)
  return body as T
}

function parseMetrics(text: string): Metrics {
  const value = (name: string) => Number(text.match(new RegExp(`^${name}\\s+([0-9.eE+-]+)$`, 'm'))?.[1] || 0)
  return {
    queries: value('nexusdb_queries_total'),
    errors: value('nexusdb_query_errors_total'),
    durationSeconds: value('nexusdb_query_duration_seconds_sum'),
  }
}

function formatDuration(nanos: number): string {
  if (!Number.isFinite(nanos) || nanos < 0) return '—'
  if (nanos < 1_000) return `${Math.round(nanos)} ns`
  if (nanos < 1_000_000) return `${(nanos / 1_000).toFixed(1)} µs`
  if (nanos < 1_000_000_000) return `${(nanos / 1_000_000).toFixed(2)} ms`
  return `${(nanos / 1_000_000_000).toFixed(2)} s`
}

function formatTime(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

function App() {
  const [page, setPage] = useState<Page>('overview')
  const [explorerMode, setExplorerMode] = useState<'tables' | 'keys'>('tables')
  const [apiURL, setApiURL] = useState(() => localStorage.getItem('nexusdb.api') || defaultAPI)
  const [refreshSeconds, setRefreshSeconds] = useState(() => Number(localStorage.getItem('nexusdb.refresh') || 5))
  const [theme, setTheme] = useState<Theme>(() => (localStorage.getItem('nexusdb.theme') as Theme) || 'dark')
  const [status, setStatus] = useState<NodeStatus | null>(null)
  const [tables, setTables] = useState<string[]>([])
  const [history, setHistory] = useState<QueryRecord[]>([])
  const [events, setEvents] = useState<EventRecord[]>([])
  const [metrics, setMetrics] = useState<Metrics>({ queries: 0, errors: 0, durationSeconds: 0 })
  const [connected, setConnected] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null)
  const [connectionError, setConnectionError] = useState('')
  const [tabs, setTabs] = useState<Tab[]>([{ id: 1, name: 'Query 1', value: defaultQuery }])
  const [activeTab, setActiveTab] = useState(1)
  const nextTab = useRef(2)
  const requests = useRef(new Set<number>())
  const [editorPrefs, setEditorPrefs] = useState<EditorPrefs>(() => {
    const size = Number(localStorage.getItem('nexusdb.editorFont'))
    return {font: [12,13,14,16,18].includes(size) ? size : 13, wrap: localStorage.getItem('nexusdb.editorWrap') !== 'false', numbers: localStorage.getItem('nexusdb.editorNumbers') !== 'false'}
  })
  const [eventFilter, setEventFilter] = useState('')
  const [settingsSaved, setSettingsSaved] = useState(false)
  const editorRef = useRef<Parameters<OnMount>[0] | null>(null)
  const executeRef = useRef<() => void>(() => undefined)
  const tab = tabs.find(t => t.id === activeTab)!
  const activeQuery = tab.value
  const queryResult = tab.result
  const updateTab = useCallback((id: number, patch: Partial<Tab>) => setTabs(current => current.map(t => t.id === id ? {...t, ...patch} : t)), [])

  const refresh = useCallback(async (showSpinner = false) => {
    if (showSpinner) setRefreshing(true)
    try {
      const [node, schema, queryHistory, eventLog, metricText] = await Promise.all([
        apiRequest<NodeStatus>(apiURL, '/status'),
        apiRequest<QueryResult>(apiURL, '/schema').catch(() => null),
        apiRequest<{ queries: QueryRecord[] }>(apiURL, '/history'),
        apiRequest<{ events: EventRecord[] }>(apiURL, '/events'),
        fetch(`${apiURL.replace(/\/$/, '')}/metrics`).then(async (response) => {
          if (!response.ok) throw new Error(`${response.status} ${response.statusText}`)
          return response.text()
        }),
      ])
      setStatus(node)
      setTables((schema?.rows ?? []).map((row) => String(row[0] ?? '')))
      setHistory(queryHistory.queries ?? [])
      setEvents(eventLog.events ?? [])
      setMetrics(parseMetrics(metricText))
      setConnected(true)
      setConnectionError('')
      setLastUpdated(new Date())
    } catch (error) {
      setConnected(false)
      setConnectionError(error instanceof Error ? error.message : 'Could not reach NexusDB')
    } finally {
      if (showSpinner) setRefreshing(false)
    }
  }, [apiURL])

  useEffect(() => {
    document.documentElement.dataset.theme = theme
    localStorage.setItem('nexusdb.theme', theme)
  }, [theme])

  useEffect(() => {
    void refresh()
    const timer = window.setInterval(() => void refresh(), refreshSeconds * 1_000)
    return () => window.clearInterval(timer)
  }, [refresh, refreshSeconds])

  const executeQuery = useCallback(async (selectedOnly = false) => {
    let query = activeQuery
    if (selectedOnly && editorRef.current) {
      const selection = editorRef.current.getSelection()
      const selected = selection && editorRef.current.getModel()?.getValueInRange(selection)
      if (selected?.trim()) query = selected
    }
    query = query.trim()
    if (!query || requests.current.has(activeTab)) return
    requests.current.add(activeTab)
    updateTab(activeTab, { running: true, error: '', result: undefined, duration: undefined })
    const start = performance.now()
    try {
      const result = await apiRequest<QueryResult>(apiURL, '/query', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ query }),
      })
      updateTab(activeTab, { duration: performance.now() - start, result: { ...result, columns: result.columns ?? [], rows: result.rows ?? [] }, mode: 'table' })
      void refresh()
    } catch (error) {
      updateTab(activeTab, { duration: performance.now() - start, error: error instanceof Error ? error.message : 'Query failed' })
      void refresh()
    } finally {
      requests.current.delete(activeTab)
      updateTab(activeTab, {running:false})
    }
  }, [activeQuery, activeTab, apiURL, refresh, updateTab])

  executeRef.current = () => { void executeQuery(true) }

  const handleEditorMount: OnMount = (editor, monaco) => {
    editorRef.current = editor
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.Enter, () => executeRef.current())
  }

  const setTabValue = (value: string | undefined) => {
    setTabs((current) => current.map((tab) => tab.id === activeTab ? { ...tab, value: value || '' } : tab))
  }

  const addTab = (value = '') => {
    const id = nextTab.current++
    setTabs((current) => [...current, { id, name: `Query ${id}`, value }])
    setActiveTab(id)
  }

  const closeTab = (id: number) => {
    if (tabs.length === 1) return
    const next = tabs.filter((tab) => tab.id !== id)
    setTabs(next)
    if (activeTab === id) setActiveTab(next[next.length - 1].id)
  }

  const exportCSV = () => {
    if (!queryResult) return
    const rows = [queryResult.columns, ...queryResult.rows.map((row) => row.map((cell) => cell == null ? '' : String(cell)))]
    const csv = rows.map((row) => row.map((cell) => `"${cell.replaceAll('"', '""')}"`).join(',')).join('\r\n')
    const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }))
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `nexusdb-query-${new Date().toISOString().replaceAll(':', '-')}.csv`
    anchor.click()
    URL.revokeObjectURL(url)
  }

  const saveSettings = () => {
    const normalized = apiURL.trim().replace(/\/$/, '')
    setApiURL(normalized || defaultAPI)
    localStorage.setItem('nexusdb.api', normalized || defaultAPI)
    localStorage.setItem('nexusdb.refresh', String(refreshSeconds))
    localStorage.setItem('nexusdb.editorFont', String(editorPrefs.font))
    localStorage.setItem('nexusdb.editorWrap', String(editorPrefs.wrap))
    localStorage.setItem('nexusdb.editorNumbers', String(editorPrefs.numbers))
    setSettingsSaved(true)
    window.setTimeout(() => setSettingsSaved(false), 2_000)
    void refresh(true)
  }

  const visibleEvents = useMemo(() => events.filter((event) => `${event.type} ${event.message}`.toLowerCase().includes(eventFilter.toLowerCase())), [events, eventFilter])

  const averageQueryMs = metrics.queries ? (metrics.durationSeconds * 1_000) / metrics.queries : 0

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand-lockup">
          <div className="brand-mark"><Database size={18} strokeWidth={2.1} /></div>
          <div><div className="brand-name">NexusDB</div><div className="brand-product">STUDIO</div></div>
          <button className="icon-button sidebar-collapse" title="Collapse sidebar"><Command size={15} /></button>
        </div>
        <button className="connection-switcher" onClick={() => setPage('settings')}>
          <span className={`connection-dot ${connected ? 'online' : 'offline'}`} />
          <span className="connection-copy"><strong>{status?.node_id || 'Local database'}</strong><small>{apiURL.replace(/^https?:\/\//, '')}</small></span>
          <ChevronDown size={14} className="muted-icon" />
        </button>
        <div className="nav-group-label">WORKSPACE</div>
        <nav className="primary-nav">
          <NavItem active={page === 'overview'} icon={<Activity size={16} />} label="Overview" onClick={() => setPage('overview')} />
          <NavItem active={page === 'query'} icon={<Terminal size={16} />} label="Query workspace" onClick={() => setPage('query')} />
          <NavItem active={page === 'data'} icon={<Table2 size={16} />} label="Data explorer" badge={tables.length ? String(tables.length) : undefined} onClick={() => setPage('data')} />
        </nav>
        <div className="nav-group-label nav-spaced">OBSERVABILITY</div>
        <nav className="primary-nav">
          <NavItem active={page === 'topology'} icon={<GitBranch size={16} />} label="Cluster topology" onClick={() => setPage('topology')} />
          <NavItem active={page === 'consensus'} icon={<GitBranch size={16} />} label="Raft consensus" onClick={() => setPage('consensus')} />
          <NavItem active={page === 'metrics'} icon={<Gauge size={16} />} label="Performance" onClick={() => setPage('metrics')} />
          <NavItem active={page === 'events'} icon={<History size={16} />} label="Logs & events" onClick={() => setPage('events')} />
        </nav>
        <div className="sidebar-bottom">
          <div className="sidebar-node-card">
            <div className="node-card-top"><span className={`connection-dot ${connected ? 'online' : 'offline'}`} />{connected ? 'Node reachable' : 'Node unreachable'}<button className="icon-button small" title="Refresh connection" onClick={() => void refresh(true)}><RefreshCw size={13} className={refreshing ? 'spin' : ''} /></button></div>
            <div className="node-card-url">{status?.listen_address || 'Check your local API'}</div>
            <div className="node-card-bottom"><span>API</span><span className={connected ? 'text-green' : 'text-red'}>{connected ? 'Connected' : 'Offline'}</span></div>
          </div>
          <NavItem active={page === 'settings'} icon={<Settings2 size={16} />} label="Settings" onClick={() => setPage('settings')} />
          <div className="profile-row"><div className="avatar">S</div><div className="profile-copy"><strong>Local workspace</strong><small>Developer mode</small></div><CircleHelp size={16} className="muted-icon" /></div>
        </div>
      </aside>

      <main className="main-area">
        <header className="topbar">
          <div className="breadcrumbs"><span>Workspace</span><span className="crumb-separator">/</span><strong>{pageTitle(page)}</strong></div>
          <div className="topbar-actions">
            <div className={`api-indicator ${connected ? 'connected' : ''}`}><span className="connection-dot" />{connected ? 'API connected' : 'API disconnected'}</div>
            <span className="topbar-divider" />
            <button className="icon-button" title="Refresh data" onClick={() => void refresh(true)}><RefreshCw size={15} className={refreshing ? 'spin' : ''} /></button>
            <button className="icon-button" title="Toggle theme" onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}>{theme === 'dark' ? <Moon size={15} /> : <Activity size={15} />}</button>
            <button className="avatar top-avatar" title="Local workspace">S</button>
          </div>
        </header>

        <div className={`connection-banner ${connected ? 'banner-hidden' : ''}`}>
          <WifiOff size={15} /><span><strong>Can’t reach the NexusDB node.</strong> {connectionError || 'Start the node and check the API URL.'}</span><button className="text-button" onClick={() => setPage('settings')}>Connection settings <ArrowUpRight size={13} /></button>
        </div>

        <section className="content-area">
          {page === 'overview' && <Overview status={status} connected={connected} tables={tables} metrics={metrics} averageQueryMs={averageQueryMs} events={events} history={history} lastUpdated={lastUpdated} onNavigate={setPage} onRunQuery={(query) => { setTabs((current) => current.map((tab) => tab.id === activeTab ? { ...tab, value: query } : tab)); setPage('query') }} />}
          {page === 'query' && <QueryWorkspace key={apiURL} apiURL={apiURL} tabs={tabs} activeTab={activeTab} activeQuery={activeQuery} result={queryResult ?? null} running={tab.running ?? false} error={tab.error ?? ''} duration={tab.duration ?? null} resultMode={tab.mode ?? 'table'} setResultMode={mode => updateTab(activeTab,{mode})} onSelectTab={setActiveTab} onSetTabValue={setTabValue} onAddTab={addTab} onCloseTab={closeTab} onEditorMount={handleEditorMount} onRun={() => void executeQuery(false)} onRunSelected={() => void executeQuery(true)} onExport={exportCSV} tables={tables} onRefreshTables={() => void refresh(true)} prefs={editorPrefs} theme={theme} history={history} openHistory={addTab} />}
          {page === 'data' && <div className="explorer-switch" aria-label="Explorer view"><button aria-pressed={explorerMode === 'tables'} onClick={() => setExplorerMode('tables')}>Tables</button><button aria-pressed={explorerMode === 'keys'} onClick={() => setExplorerMode('keys')}>Native keys</button></div>}
          {page === 'data' && explorerMode === 'keys' && <NativeKeys key={apiURL} api={apiURL}/>}
          {page === 'data' && explorerMode === 'tables' && <TableExplorer key={apiURL} api={apiURL} tables={tables} refreshSchema={() => void refresh(true)} openQuery={table => { setPage('query'); setTabValue(`SELECT * FROM ${table} LIMIT 100;`) }} />}
          {page === 'topology' && <Topology api={apiURL} />}
          {page === 'consensus' && <ConsensusPage status={status} connected={connected} lastUpdated={lastUpdated} />}
          {page === 'metrics' && <MetricsPage metrics={metrics} averageQueryMs={averageQueryMs} history={history} connected={connected} />}
          {page === 'events' && <EventsPage events={visibleEvents} history={history} filter={eventFilter} setFilter={setEventFilter} connected={connected} />}
          {page === 'settings' && <SettingsPage prefs={editorPrefs} setPrefs={setEditorPrefs} nodeID={status?.node_id} apiURL={apiURL} setApiURL={setApiURL} refreshSeconds={refreshSeconds} setRefreshSeconds={setRefreshSeconds} theme={theme} setTheme={setTheme} connected={connected} onSave={saveSettings} saved={settingsSaved} onRefresh={() => void refresh(true)} />}
        </section>
        <footer className="statusbar"><span><span className={`connection-dot ${connected ? 'online' : 'offline'}`} />{connected ? `${status?.node_id} · ${status?.raft_role || 'Raft starting'}` : 'Disconnected'}</span><span>{lastUpdated ? `Updated ${lastUpdated.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}` : 'Waiting for node'}</span><span className="statusbar-right"><span>Go node</span><span className="status-dot-sep">·</span><span>Local workspace</span></span></footer>
      </main>
    </div>
  )
}

function NavItem({ active, icon, label, badge, onClick }: { active: boolean; icon: ReactNode; label: string; badge?: string; onClick: () => void }) {
  return <button aria-label={label} title={label} className={`nav-item ${active ? 'active' : ''}`} onClick={onClick}>{icon}<span>{label}</span>{badge && <small>{badge}</small>}</button>
}

function pageTitle(page: Page) {
  return ({ topology: 'Cluster topology', overview: 'Overview', query: 'Query workspace', data: 'Data explorer', consensus: 'Raft consensus', metrics: 'Performance', events: 'Logs & events', settings: 'Settings' } as const)[page]
}

function PageHeading({ eyebrow, title, description, action }: { eyebrow?: string; title: string; description: string; action?: ReactNode }) {
  return <div className="page-heading"><div>{eyebrow && <div className="eyebrow">{eyebrow}</div>}<h1>{title}</h1><p>{description}</p></div>{action && <div className="heading-action">{action}</div>}</div>
}

function Overview({ status, connected, tables, metrics, averageQueryMs, events, history, lastUpdated, onNavigate, onRunQuery }: {
  status: NodeStatus | null; connected: boolean; tables: string[]; metrics: Metrics; averageQueryMs: number
  events: EventRecord[]; history: QueryRecord[]; lastUpdated: Date | null; onNavigate: (page: Page) => void; onRunQuery: (query: string) => void
}) {
  const memberCount = status ? (status.raft_peer_count || 0) + 1 : null
  return <>
    <PageHeading eyebrow="LOCAL NODE" title="Node overview" description="A live view of your NexusDB node and the activity it has reported." action={<button className="button secondary" onClick={() => onNavigate('settings')}><Settings2 size={15} /> Connection settings</button>} />
    <div className="overview-meta"><span className={`health-pill ${connected ? 'healthy' : 'unhealthy'}`}><span className="connection-dot" />{connected ? 'Node online' : 'Node offline'}</span><span className="meta-separator" />{status?.node_id || 'No node selected'}<span className="meta-separator">·</span>{lastUpdated ? `Last updated ${lastUpdated.toLocaleTimeString()}` : 'No live data yet'}</div>
    <div className="metrics-grid overview-metrics">
      <MetricCard label="Raft role" value={status?.raft_role || '—'} icon={<GitBranch size={16} />} detail={status?.raft_leader_id ? `Leader · ${status.raft_leader_id}` : 'Waiting for election'} tone={status?.raft_role === 'leader' ? 'green' : 'neutral'} />
      <MetricCard label="Current term" value={status?.raft_term == null ? '—' : `#${status.raft_term}`} icon={<Activity size={16} />} detail={memberCount == null ? 'Membership unavailable' : `${memberCount} configured member${memberCount === 1 ? '' : 's'}`} />
      <MetricCard label="Queries handled" value={connected ? metrics.queries.toLocaleString() : '—'} icon={<Terminal size={16} />} detail="Since node process started" />
      <MetricCard label="Average query time" value={connected && metrics.queries ? formatDuration(averageQueryMs * 1_000_000) : '—'} icon={<Clock3 size={16} />} detail={`${metrics.errors.toLocaleString()} reported errors`} />
    </div>
    <div className="overview-grid">
      <section className="panel cluster-panel">
        <div className="panel-heading"><div><h2>Node state</h2><p>Live state from the local NexusDB process</p></div><button className="icon-button" title="View Raft state" onClick={() => onNavigate('consensus')}><ArrowUpRight size={15} /></button></div>
        {status ? <div className="node-detail-card">
          <div className="node-detail-icon"><Database size={19} /></div><div className="node-detail-main"><div className="node-detail-title">{status.node_id}<span className={`role-badge ${status.raft_role || ''}`}>{status.raft_role || 'starting'}</span></div><div className="node-detail-address">HTTP {status.listen_address}</div></div><ShieldCheck size={16} className={connected ? 'text-green' : 'text-muted'} />
          <div className="node-detail-stats"><div><small>Leader</small><strong>{status.raft_leader_id || 'None elected'}</strong></div><div><small>Voted for</small><strong>{status.raft_voted_for || '—'}</strong></div><div><small>Configured peers</small><strong>{status.raft_peer_count ?? 0}</strong></div></div>
        </div> : <EmptyState icon={<WifiOff size={19} />} title="Node details unavailable" text="Connect to a running NexusDB node to inspect its state." />}
        <div className="notice-row"><LockKeyhole size={14} /><span>Each key mutation waits for majority commitment before applying.</span><button className="text-button compact" onClick={() => onNavigate('consensus')}>Details</button></div>
      </section>
      <section className="panel quick-panel">
        <div className="panel-heading"><div><h2>Quick start</h2><p>Jump into a common workflow</p></div></div>
        <button className="quick-action" onClick={() => onRunQuery('SHOW TABLES;')}><span className="quick-icon"><Table2 size={16} /></span><span><strong>Browse schema</strong><small>Inspect tables and columns</small></span><ArrowUpRight size={14} /></button>
        <button className="quick-action" onClick={() => onRunQuery('SELECT *\nFROM students\nLIMIT 100;')}><span className="quick-icon"><FileCode2 size={16} /></span><span><strong>Open query workspace</strong><small>Write and run a query</small></span><ArrowUpRight size={14} /></button>
        <button className="quick-action" onClick={() => onNavigate('events')}><span className="quick-icon"><History size={16} /></span><span><strong>Review recent activity</strong><small>{events.length} events currently available</small></span><ArrowUpRight size={14} /></button>
      </section>
      <section className="panel activity-panel">
        <div className="panel-heading"><div><h2>Recent events</h2><p>Latest events emitted by this API process</p></div><button className="text-button" onClick={() => onNavigate('events')}>View all <ArrowUpRight size={13} /></button></div>
        {events.length ? <div className="event-list compact-list">{events.slice(-5).reverse().map((event, index) => <EventRow key={`${event.at}-${index}`} event={event} />)}</div> : <EmptyState icon={<Activity size={17} />} title="No events reported" text="Query activity will appear here." />}
      </section>
      <section className="panel history-panel">
        <div className="panel-heading"><div><h2>Recent queries</h2><p>Recent requests handled by this node</p></div><button className="text-button" onClick={() => onNavigate('events')}>View history <ArrowUpRight size={13} /></button></div>
        {history.length ? <div className="query-history-list">{history.slice(-5).reverse().map((item, index) => <HistoryRow key={`${item.at}-${index}`} item={item} onClick={() => onRunQuery(item.query)} />)}</div> : <EmptyState icon={<History size={17} />} title="No queries yet" text="Run a query to start building history." />}
      </section>
    </div>
    <div className="overview-bottom-note"><span><HardDrive size={13} /> {tables.length} persisted table{tables.length === 1 ? '' : 's'}</span><span>Metrics are process-local and reset when the node restarts.</span></div>
  </>
}

function MetricCard({ label, value, icon, detail, tone = 'neutral' }: { label: string; value: string; icon: ReactNode; detail: string; tone?: string }) {
  return <div className="metric-card"><div className="metric-top"><span>{label}</span><span className="metric-icon">{icon}</span></div><div className={`metric-value ${tone === 'green' ? 'metric-green' : ''}`}>{value}</div><div className="metric-detail">{detail}</div></div>
}

function EventRow({ event }: { event: EventRecord }) {
  const failed = event.type.includes('error')
  return <div className="event-row"><span className={`event-mark ${failed ? 'error' : 'success'}`}>{failed ? <AlertCircle size={13} /> : <Check size={13} />}</span><div className="event-copy"><strong>{event.type}</strong><small>{event.message}</small></div><time>{formatTime(event.at)}</time></div>
}

function HistoryRow({ item, onClick }: { item: QueryRecord; onClick: () => void }) {
  const cells = <><span className="history-type">{queryKind(item.query)}</span><code>{item.query.replace(/\s+/g, ' ').slice(0, 85)}</code><span className="history-duration">{formatDuration(item.duration_ns)}</span><time>{formatTime(item.at)}</time></>
  if (item.query.startsWith('KV ')) return <div className="history-row">{cells}</div>
  return <button className="history-row" onClick={onClick}>{cells}</button>
}

function queryKind(query: string) { return query.trim().split(/\s+/)[0]?.toUpperCase() || 'QUERY' }

function EmptyState({ icon, title, text }: { icon: ReactNode; title: string; text: string }) {
  return <div className="empty-state"><span>{icon}</span><strong>{title}</strong><small>{text}</small></div>
}

function QueryWorkspace({ apiURL, tabs, activeTab, activeQuery, result, running, error, duration, resultMode, setResultMode, onSelectTab, onSetTabValue, onAddTab, onCloseTab, onEditorMount, onRun, onRunSelected, onExport, tables, onRefreshTables, prefs, theme, history, openHistory }: {
  apiURL: string
  tabs: Tab[]; activeTab: number; activeQuery: string; result: QueryResult | null; running: boolean; error: string; duration: number | null
  resultMode: 'table' | 'json'; setResultMode: (value: 'table' | 'json') => void; onSelectTab: (id: number) => void
  onSetTabValue: (value: string | undefined) => void; onAddTab: () => void; onCloseTab: (id: number) => void
  onEditorMount: OnMount; onRun: () => void; onRunSelected: () => void; onExport: () => void; tables: string[]; onRefreshTables: () => void; prefs: EditorPrefs; theme: Theme; history: QueryRecord[]; openHistory: (query: string) => void
}) {
  const [schemaTable, setSchemaTable] = useState('')
  const [schemaDetail, setSchemaDetail] = useState<QueryResult | null>(null)
  const [schemaError, setSchemaError] = useState('')
  const [split, setSplit] = useState(() => clampSplit(Number(localStorage.getItem('nexusdb.editorSplit')) || 55))
  const workspaceEditor = useRef<Parameters<OnMount>[0] | null>(null)
  const [ready, setReady] = useState(false)
  const schemaRequest = useRef(0)
  const vocabulary = useRef({tables, columns: [] as string[]})
  vocabulary.current = {tables, columns: (schemaDetail?.rows ?? []).map(row => String(row[0]))}
  const mount: OnMount = (editor, monaco) => {
    workspaceEditor.current = editor
    const provider = registerSuggestions(monaco, () => vocabulary.current)
    editor.onDidDispose(() => { provider.dispose(); if (workspaceEditor.current === editor) { workspaceEditor.current = null; setReady(false) } })
    onEditorMount(editor, monaco)
    setReady(true)
  }
  const fetchSchema = async (table: string) => {
    const sequence = ++schemaRequest.current
    setSchemaTable(table)
    setSchemaDetail(null)
    setSchemaError('')
    try {
      const detail = await apiRequest<QueryResult>(apiURL, `/schema/${encodeURIComponent(table)}`)
      if (sequence === schemaRequest.current) setSchemaDetail(detail)
    } catch (err) {
      if (sequence === schemaRequest.current) setSchemaError(err instanceof Error ? err.message : 'Schema could not be loaded')
    }
  }
  const recentSQL = history.filter(item => !item.query.startsWith('KV ')).slice(-30).reverse()
  return <div className="query-page">
    <PageHeading eyebrow="SQL EDITOR" title="Query workspace" description="Run SQL-like statements against the connected NexusDB node." action={<button className="button primary" onClick={onRun} disabled={running}><Play size={14} fill="currentColor" />{running ? 'Running…' : 'Run query'}<kbd>Ctrl ↵</kbd></button>} />
    <div className="query-workspace panel">
      <div className="query-tabs-bar"><div className="query-tabs">{tabs.map(tab => <div key={tab.id} className={`query-tab ${tab.id === activeTab ? 'selected' : ''}`}>
        <button className="tab-activate" aria-pressed={tab.id === activeTab} onClick={() => onSelectTab(tab.id)}><FileCode2 size={14}/>{tab.name}</button>
        {tabs.length > 1 && <button className="tab-close" aria-label={`Close ${tab.name}`} onClick={() => onCloseTab(tab.id)}><X size={12}/></button>}
      </div>)}<button className="add-tab" title="New query tab" onClick={() => onAddTab()}><Plus size={14} /></button></div><div className="editor-tools"><select className="query-history-select" aria-label="Open query from history" value="" disabled={!recentSQL.length} onChange={event => { if (event.target.value !== '') openHistory(recentSQL[Number(event.target.value)].query) }}><option value="">History</option>{recentSQL.map((item,i) => <option key={i} value={i}>{formatTime(item.at)} · {item.query.slice(0,100)}</option>)}</select><button className="subtle-button" disabled={!ready} onClick={() => void workspaceEditor.current?.getAction('editor.action.formatDocument')?.run()}>Format SQL</button><button className="subtle-button" onClick={onRunSelected}>Run selection</button><span className="tool-divider" /><span className="language-label">SQL-like</span></div></div>
      <div className="query-editor-layout">
        <aside className="schema-sidebar"><div className="schema-heading"><span>DATABASE</span><button className="icon-button small" title="Refresh tables" onClick={onRefreshTables}><RefreshCw size={13} /></button></div><div className="schema-db"><Database size={14} /><span>nexusdb</span><span className="schema-local-tag">LOCAL</span></div><div className="schema-section-title"><span>TABLES</span><small>{tables.length}</small></div>
          {tables.length ? tables.map((table) => <div className="schema-table-block" key={table}><button className={`schema-table ${schemaTable === table ? 'selected' : ''}`} onClick={() => void fetchSchema(table)}><Table2 size={14} /><span>{table}</span><ChevronDown size={12} /></button>{schemaTable === table && schemaDetail && <div className="schema-columns">{schemaDetail.rows.map((row, index) => <div className="schema-column" key={`${table}-${index}`}><span className={row[2] ? 'pk-key' : ''}>{row[2] ? <LockKeyhole size={11} /> : <span className="column-dot" />}</span><span>{String(row[0])}</span><small>{String(row[1])}</small></div>)}</div>}{schemaTable === table && schemaError && <small className="schema-error">{schemaError}</small>}</div>) : <div className="schema-empty">No tables found</div>}
        </aside>
        <div className="editor-main" style={{gridTemplateRows:`minmax(0, ${split}fr) 8px minmax(0, ${100-split}fr)`}}><div id="query-editor" className="monaco-wrap"><Editor key={activeTab} height="100%" beforeMount={registerDialect} language={dialect} theme={theme === 'dark' ? 'vs-dark' : 'vs'} value={activeQuery} onChange={onSetTabValue} onMount={mount} options={{ minimap: { enabled: false }, fontSize: prefs.font, lineNumbers: prefs.numbers ? 'on' : 'off', scrollBeyondLastLine: false, wordWrap: prefs.wrap ? 'on' : 'off', wordBasedSuggestions: 'off', tabSize: 2, automaticLayout: true, padding: { top: 16 }, renderLineHighlight: 'line', overviewRulerLanes: 0, scrollbar: { verticalScrollbarSize: 8, horizontalScrollbarSize: 8 }, suggestOnTriggerCharacters: true }} /></div>
          <EditorSplitter value={split} change={value => { setSplit(value); localStorage.setItem('nexusdb.editorSplit', String(value)) }}/>
          <div className="result-panel"><div className="result-header"><div className="result-title"><span>RESULTS</span>{result && <span className="result-count">{result.rows.length} row{result.rows.length === 1 ? '' : 's'}</span>}{error && <span className="result-error-label"><AlertCircle size={12} /> Query error</span>}</div><div className="result-actions"><button className={`result-mode ${resultMode === 'table' ? 'active' : ''}`} onClick={() => setResultMode('table')} disabled={!result}>Table</button><button className={`result-mode ${resultMode === 'json' ? 'active' : ''}`} onClick={() => setResultMode('json')} disabled={!result}>JSON</button><button className="icon-button small" title="Export CSV" onClick={onExport} disabled={!result || !result.columns.length}><Download size={13} /></button></div></div>
            <div className="result-body">{running ? <div className="result-empty"><LoaderCircle size={18} className="spin" /><span>Executing query…</span></div> : error ? <div className="error-panel"><AlertCircle size={16} /><div><strong>Query failed</strong><pre>{error}</pre></div></div> : result ? resultMode === 'json' ? <pre className="json-result">{JSON.stringify(result, null, 2)}</pre> : result.columns.length ? <DataTable columns={result.columns} rows={result.rows} maxRows={1000} /> : <div className="result-empty success-result"><Check size={17} /><span>{result.rows_affected} row{result.rows_affected === 1 ? '' : 's'} affected</span></div> : <div className="result-empty"><Terminal size={17} /><span>Run a query to see results</span><small>Use Ctrl + Enter to execute the current selection</small></div>}</div>
            <div className="result-footer"><span>{duration != null ? <><Clock3 size={12} /> {formatDuration(duration * 1_000_000)}</> : 'Ready'}</span>{result?.consensus && <span className="result-consensus" title={`Leader ${result.consensus.node} · term ${result.consensus.term}`}>Committed through {result.consensus.commit_index} · Applied through {result.consensus.applied_index}</span>}<span>{result ? `${result.rows_affected} affected` : 'No result'}</span></div>
          </div>
        </div>
      </div>
    </div>
  </div>
}

function DataTable({ columns, rows, maxRows }: { columns: string[]; rows: unknown[][]; maxRows: number }) {
  const displayed = rows.slice(0, maxRows)
  return <div className="data-table-wrap"><table className="data-table"><thead><tr><th className="row-number">#</th>{columns.map((column) => <th key={column}>{column}</th>)}</tr></thead><tbody>{displayed.map((row, index) => <tr key={index}><td className="row-number">{index + 1}</td>{columns.map((column, cell) => <td key={`${index}-${column}`}>{renderCell(row[cell])}</td>)}</tr>)}</tbody></table>{rows.length > maxRows && <div className="table-truncated">Showing first {maxRows.toLocaleString()} rows.</div>}</div>
}

function renderCell(value: unknown) {
  if (value == null) return <span className="null-value">NULL</span>
  if (typeof value === 'boolean') return <span className={`boolean-value ${value ? 'true' : 'false'}`}>{String(value)}</span>
  if (typeof value === 'object') return <code>{JSON.stringify(value)}</code>
  return String(value)
}

function ConsensusPage({ status, connected, lastUpdated }: { status: NodeStatus | null; connected: boolean; lastUpdated: Date | null }) {
  return <>
    <PageHeading eyebrow="CONSENSUS" title="Raft consensus" description="Election, replicated log, and commit progress reported by this node." action={<span className={`health-pill ${connected ? 'healthy' : 'unhealthy'}`}><span className="connection-dot" />{connected ? 'Live status' : 'Disconnected'}</span>} />
    <div className="metrics-grid consensus-metrics">
      <MetricCard label="Role" value={status?.raft_role || '—'} icon={<GitBranch size={16} />} detail={status?.raft_leader_id ? `Leader: ${status.raft_leader_id}` : 'No leader reported'} tone={status?.raft_role === 'leader' ? 'green' : 'neutral'} />
      <MetricCard label="Current term" value={status?.raft_term == null ? '—' : String(status.raft_term)} icon={<Activity size={16} />} detail="Persisted across node restart" />
      <MetricCard label="Vote recorded" value={status?.raft_voted_for || '—'} icon={<Check size={16} />} detail="One candidate per term" />
      <MetricCard label="Configured peers" value={status?.raft_peer_count == null ? '—' : String(status.raft_peer_count)} icon={<Wifi size={16} />} detail="Static membership from process config" />
      <MetricCard label="Commit index" value={status?.raft_commit_index == null ? '—' : String(status.raft_commit_index)} icon={<Check size={16} />} detail="Leader's committed prefix" />
      <MetricCard label="Last applied" value={status?.raft_last_applied == null ? '—' : String(status.raft_last_applied)} icon={<Database size={16} />} detail="State machine progress" />
      <MetricCard label="Last log index" value={status?.raft_last_log_index == null ? '—' : String(status.raft_last_log_index)} icon={<GitBranch size={16} />} detail="Includes any uncommitted suffix" />
    </div>
    <div className="panel consensus-panel"><div className="panel-heading"><div><h2>Local log state</h2><p>Fetched from this node's status endpoint</p></div><span className="live-label"><span className={`connection-dot ${connected ? 'online' : 'offline'}`} />{connected ? 'LIVE' : 'OFFLINE'}</span></div>
      {status ? <div className="consensus-node-card"><div className="consensus-node-icon"><Database size={20} /></div><div className="consensus-node-info"><strong>{status.node_id}</strong><span>{status.listen_address}</span></div><span className={`role-badge ${status.raft_role || ''}`}>{status.raft_role || 'starting'}</span><div className="consensus-node-meta"><span>Term <b>{status.raft_term ?? '—'}</b></span><span>Leader <b>{status.raft_leader_id || 'None'}</b></span><span>Vote <b>{status.raft_voted_for || '—'}</b></span><span>Commit <b>{status.raft_commit_index ?? 0}</b></span></div></div> : <EmptyState icon={<WifiOff size={17} />} title="Raft status unavailable" text="Connect to a NexusDB node to inspect election state." />}
      <div className="consensus-disclaimer"><AlertCircle size={15} /><div><strong>Current consistency limits</strong><p>SQL statements require a current leader and majority-confirmed barrier. Data writes then wait for majority log replication before applying. Follower requests fail; multi-key SQL statements can partially commit, and a write that loses quorum can have an uncertain outcome.</p></div></div>
      <div className="consensus-footer"><span>Static peer membership</span><span>Last status update: {lastUpdated ? lastUpdated.toLocaleTimeString() : '—'}</span></div>
    </div>
  </>
}

function MetricsPage({ metrics, averageQueryMs, history, connected }: { metrics: Metrics; averageQueryMs: number; history: QueryRecord[]; connected: boolean }) {
  return <>
    <PageHeading eyebrow="OBSERVABILITY" title="Performance" description="Process-local query counters reported by the REST API." action={<span className="data-source-label"><span className="connection-dot" />{connected ? 'Live counters' : 'Unavailable'}</span>} />
    <div className="metrics-grid performance-metrics">
      <MetricCard label="Queries total" value={connected ? metrics.queries.toLocaleString() : '—'} icon={<Terminal size={16} />} detail="Since process start" />
      <MetricCard label="Errors total" value={connected ? metrics.errors.toLocaleString() : '—'} icon={<AlertCircle size={16} />} detail={metrics.queries ? `${((metrics.errors / metrics.queries) * 100).toFixed(1)}% of handled queries` : 'No query samples'} />
      <MetricCard label="Average observed duration" value={connected && metrics.queries ? formatDuration(averageQueryMs * 1_000_000) : '—'} icon={<Clock3 size={16} />} detail="Cumulative duration ÷ query count" />
      <MetricCard label="History samples" value={connected ? history.length.toLocaleString() : '—'} icon={<History size={16} />} detail="Bounded to 500 recent requests" />
    </div>
    <section className="panel metrics-note-panel"><div className="metrics-note-icon"><Gauge size={19} /></div><div><h2>Available measurements</h2><p>The current node exposes real query totals, errors, and cumulative execution time. It does not yet export latency histograms or CPU, memory, disk, or replication metrics.</p><div className="metric-source"><span className="connection-dot" /> Source: <code>GET /metrics</code></div></div></section>
    <section className="panel metric-history-panel"><div className="panel-heading"><div><h2>Recent query durations</h2><p>Durations returned by actual node requests</p></div><span className="plain-tag">LAST {Math.min(history.length, 10)}</span></div>{history.length ? <div className="duration-list">{history.slice(-10).reverse().map((query, index) => <div className="duration-row" key={`${query.at}-${index}`}><span className={`duration-state ${query.error ? 'failed' : ''}`} /> <code>{query.query.replace(/\s+/g, ' ').slice(0, 100)}</code><span className="duration-value">{formatDuration(query.duration_ns)}</span><time>{formatTime(query.at)}</time></div>)}</div> : <EmptyState icon={<Clock3 size={17} />} title="No query samples" text="Execute a query to populate process metrics." />}</section>
  </>
}

function EventsPage({ events, history, filter, setFilter, connected }: { events: EventRecord[]; history: QueryRecord[]; filter: string; setFilter: (value: string) => void; connected: boolean }) {
  const historyEvents: EventRecord[] = history.map((item) => ({ at: item.at, type: item.error ? 'query.error' : 'query.completed', message: item.error || item.query }))
  const source = events.length ? events : historyEvents
  const filtered = source.filter((event) => `${event.type} ${event.message}`.toLowerCase().includes(filter.toLowerCase()))
  return <>
    <PageHeading eyebrow="OBSERVABILITY" title="Logs & events" description="Recent query activity recorded by the connected node." action={<span className={`health-pill ${connected ? 'healthy' : 'unhealthy'}`}><span className="connection-dot" />{connected ? 'Live feed' : 'Disconnected'}</span>} />
    <section className="panel logs-panel"><div className="logs-toolbar"><div className="logs-toolbar-copy"><strong>Node event stream</strong><small>{connected ? `${source.length} recent entries · bounded history` : 'Connect to load events'}</small></div><label className="search-field log-search"><Search size={14} /><input value={filter} onChange={(event) => setFilter(event.target.value)} placeholder="Filter events" /></label><button className="filter-button"><ArrowDown size={13} /> Newest first</button></div>
      {filtered.length ? <div className="logs-table"><div className="logs-table-header"><span>SEVERITY</span><span>EVENT</span><span>DETAILS</span><span>TIME</span></div>{filtered.slice().reverse().map((event, index) => <div className="logs-table-row" key={`${event.at}-${index}`}><span><span className={`severity ${event.type.includes('error') ? 'severity-error' : 'severity-info'}`} />{event.type.includes('error') ? 'ERROR' : 'INFO'}</span><strong>{event.type}</strong><code>{event.message}</code><time>{formatTime(event.at)}</time></div>)}</div> : <EmptyState icon={<History size={17} />} title={connected ? 'No matching events' : 'Event feed unavailable'} text={connected ? 'Try another search or run a query.' : 'Check the API connection in Settings.'} />}
      <div className="logs-footer"><span>{filtered.length} event{filtered.length === 1 ? '' : 's'}</span><span>Event history is process-local and bounded</span></div>
    </section>
  </>
}

function SettingsPage({ prefs, setPrefs, nodeID, apiURL, setApiURL, refreshSeconds, setRefreshSeconds, theme, setTheme, connected, onSave, saved, onRefresh }: {
  prefs: EditorPrefs; setPrefs: (prefs: EditorPrefs) => void; nodeID?: string
  apiURL: string; setApiURL: (value: string) => void; refreshSeconds: number; setRefreshSeconds: (value: number) => void
  theme: Theme; setTheme: (value: Theme) => void; connected: boolean; onSave: () => void; saved: boolean; onRefresh: () => void
}) {
  return <>
    <PageHeading eyebrow="PREFERENCES" title="Settings" description="Configure the local API connection and Studio refresh behavior." action={<button className="button primary" onClick={onSave}>{saved ? <Check size={15} /> : null}{saved ? 'Saved' : 'Save settings'}</button>} />
    <div className="settings-layout">
      <section className="panel settings-panel"><div className="settings-section-heading"><div className="settings-icon"><Wifi size={16} /></div><div><h2>Cluster connection</h2><p>Connect Studio to a running NexusDB node.</p></div></div><div className="settings-field"><label htmlFor="api-url">REST API URL</label><div className="settings-input-row"><input id="api-url" value={apiURL} onChange={(event) => setApiURL(event.target.value)} placeholder="http://127.0.0.1:8080" /><button className="button secondary" onClick={onRefresh}><RefreshCw size={14} /> Test connection</button></div><small>Local default: http://127.0.0.1:8080</small></div><div className="connection-test-row"><span className={`connection-dot ${connected ? 'online' : 'offline'}`} /><span>{connected ? 'Connection is responding' : 'Connection has not been verified'}</span><ExternalLink size={13} /></div></section>
      <section className="panel settings-panel"><div className="settings-section-heading"><div className="settings-icon"><RefreshCw size={16} /></div><div><h2>Refresh interval</h2><p>How often Studio requests current node data.</p></div></div><div className="settings-field"><label htmlFor="refresh-rate">Dashboard refresh</label><select id="refresh-rate" value={refreshSeconds} onChange={(event) => setRefreshSeconds(Number(event.target.value))}><option value={2}>2 seconds</option><option value={5}>5 seconds</option><option value={10}>10 seconds</option><option value={30}>30 seconds</option></select><small>Query results update after each execution.</small></div></section>
      <section className="panel settings-panel"><div className="settings-section-heading"><div className="settings-icon"><Moon size={16} /></div><div><h2>Appearance</h2><p>Choose a theme for this browser.</p></div></div><div className="theme-options"><button className={`theme-option ${theme === 'dark' ? 'selected' : ''}`} onClick={() => setTheme('dark')}><span className="theme-preview dark-preview"><i /><i /><i /></span><strong>Dark</strong>{theme === 'dark' && <Check size={14} />}</button><button className={`theme-option ${theme === 'light' ? 'selected' : ''}`} onClick={() => setTheme('light')}><span className="theme-preview light-preview"><i /><i /><i /></span><strong>Light</strong>{theme === 'light' && <Check size={14} />}</button></div></section>
      <section className="panel settings-panel"><div className="settings-section-heading"><div className="settings-icon"><Terminal size={16}/></div><h2>Query editor</h2></div>
        <div className="settings-field"><label htmlFor="editor-font">Font size</label><select id="editor-font" value={prefs.font} onChange={e => setPrefs({...prefs, font:Number(e.target.value)})}>{[12,13,14,16,18].map(n => <option key={n} value={n}>{n} px</option>)}</select></div>
        <label className="editor-pref"><input type="checkbox" checked={prefs.wrap} onChange={e => setPrefs({...prefs, wrap:e.target.checked})}/>Wrap long lines</label>
        <label className="editor-pref"><input type="checkbox" checked={prefs.numbers} onChange={e => setPrefs({...prefs, numbers:e.target.checked})}/>Show line numbers</label></section>
      <section className="panel settings-panel about-panel"><div className="settings-section-heading"><div className="settings-icon"><Database size={16} /></div><div><h2>Local configuration</h2><p>Values reported by the node process.</p></div></div><div className="config-list"><div><span>Node identifier</span><code>{connected ? nodeID : '—'}</code></div><div><span>HTTP API</span><code>{apiURL}</code></div><div><span>Security</span><code>Loopback default · no auth</code></div><div><span>Frontend version</span><code>Studio 0.1.0</code></div></div></section>
      <div className="settings-security-note"><LockKeyhole size={14} /><span>The node has no authentication yet. Keep it on loopback and do not expose it to an untrusted network.</span></div>
    </div>
  </>
}

export default App
