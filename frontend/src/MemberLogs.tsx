import { useEffect, useState } from 'react'
import { Download } from 'lucide-react'

type Log = {
  at: string
  type: string
  level: 'info' | 'warn' | 'error'
  source: string
  sequence: number
  message: string
  term?: number
  role?: string
  peer?: string
  index?: number
  duration_ns?: number
}
type Snapshot = { node: string; members: string[]; at: string; events: Log[] }

export default function MemberLogs({api,interval}:{api:string;interval:number}) {
  const [node, setNode] = useState('')
  const [members, setMembers] = useState<string[]>([])
  const [sample, setSample] = useState<Snapshot|null>(null)
  const [error, setError] = useState('')
  const [severity, setSeverity] = useState('')
  const [search, setSearch] = useState('')
  const [after, setAfter] = useState('')
  const [before, setBefore] = useState('')
  const [newest, setNewest] = useState(true)
  const [expanded, setExpanded] = useState('')
  useEffect(() => {
    const abort = new AbortController()
    let timer = 0
    setSample(null)
    setError('')
    setExpanded('')
    async function poll() {
      try {
        const res = await fetch(api.replace(/\/$/,'')+'/logs?node='+encodeURIComponent(node),{signal:abort.signal})
        const body = await res.json()
        if (!res.ok) throw new Error(body.error || res.statusText)
        if (!abort.signal.aborted) {setSample(body); setMembers(body.members); setError('')}
      } catch(e) {
        if (!abort.signal.aborted) {setSample(null);setError(e instanceof Error ? e.message : 'Could not load member logs')}
      } finally {
        if (!abort.signal.aborted) timer=window.setTimeout(poll,interval*1000)
      }
    }
    void poll()
    return () => {abort.abort();window.clearTimeout(timer)}
  },[api,node,interval])
  const lower = after ? new Date(after).getTime() : -Infinity
  const upper = before ? new Date(before).getTime() + 59999 : Infinity
  const term = search.trim().toLowerCase()
  const filtered = (sample?.events ?? []).filter(event => {
    const at = Date.parse(event.at)
    return (!severity || event.level === severity) && at >= lower && at <= upper &&
      (!term || JSON.stringify(event).toLowerCase().includes(term))
  })
  if (!newest) filtered.reverse()
  function download() {
    if (!sample) return
    const contents = filtered.map(event => JSON.stringify({node:sample.node,...event})).join('\n')+'\n'
    const url = URL.createObjectURL(new Blob([contents],{type:'application/x-ndjson'}))
    const a = document.createElement('a')
    a.href = url
    a.download = 'nexusdb-logs-'+sample.node+'.ndjson'
    a.click()
    window.setTimeout(()=>URL.revokeObjectURL(url),0)
  }
  return <>
    <div className="page-heading"><div><h1>Logs &amp; events</h1><p>{sample ? sample.node+' · sampled at '+new Date(sample.at).toLocaleTimeString() : 'Query activity and Raft protocol events'}</p></div>
      <button className="button secondary" disabled={!filtered.length} onClick={download}><Download size={15}/>Export logs</button></div>
    <div className="raft-filters log-filters">
      <label>Node<select aria-label="Node" value={node} onChange={e=>setNode(e.target.value)}><option value="">Serving node</option>{members.map(id=><option key={id}>{id}</option>)}</select></label>
      <label>Severity<select aria-label="Severity" value={severity} onChange={e=>setSeverity(e.target.value)}><option value="">All levels</option><option value="info">Info</option><option value="warn">Warning</option><option value="error">Error</option></select></label>
      <label>From<input type="datetime-local" value={after} onChange={e=>setAfter(e.target.value)}/></label>
      <label>Through<input type="datetime-local" value={before} onChange={e=>setBefore(e.target.value)}/></label>
      <label>Search events<input type="search" value={search} onChange={e=>setSearch(e.target.value)} /></label>
    </div>
    {error && <p role="alert" className="record-error">{error}</p>}
    {lower>upper && <p role="alert">The end time precedes the start time.</p>}
    {sample && <section className="panel" aria-label="Member log">
      <div className="panel-heading"><h2>{filtered.length} matching events</h2><button className="filter-button" onClick={()=>setNewest(!newest)}>{newest?'Newest first':'Oldest first'}</button></div>
      <div className="member-log">{filtered.map(event=>{
        const id = [sample.node,event.source,event.sequence,event.at].join('/')
        return <article key={id}><button className="log-entry" aria-expanded={expanded===id} onClick={()=>setExpanded(expanded===id?'':id)}>
          <span className={'log-level level-'+event.level}>{event.level}</span><strong>{event.type}</strong><span>{event.message}</span><time dateTime={event.at}>{new Date(event.at).toLocaleTimeString()}</time>
        </button>{expanded===id && <pre aria-label="Event details">{JSON.stringify({node:sample.node,...event},null,2)}</pre>}</article>
      })}</div>
      {!filtered.length && <p className="record-hint">No events match these filters.</p>}
    </section>}
  </>
}
