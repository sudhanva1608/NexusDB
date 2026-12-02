import { useEffect, useState } from 'react'

type Event = { sequence: number; at: string; type: string; role: string; peer?: string; index: number; count?: number; term: number; duration_ns?: number }
type Entry = { index: number; term: number; operation: string; value_bytes: number }
type Sample = {
  status: { id: string; term: number; role: string; leader_id?: string; voted_for?: string; commit_index: number; last_applied: number; last_log_index: number; last_error?: string }
  members: string[]; snapshot_index: number; entries: Entry[] | null; events: Event[] | null; elections: Event[] | null
}

export default function RaftInspector({ api, interval }: {api: string; interval: number}) {
  const [node,setNode] = useState('')
  const [members,setMembers] = useState<string[]>([])
  const [sample,setSample] = useState<Sample | null>(null)
  const [error,setError] = useState('')
  const [view,setView] = useState<'events'|'elections'|'entries'>('events')
  const [kind,setKind] = useState('')
  const [minutes,setMinutes] = useState(0)
  const [at,setAt] = useState(0)
  useEffect(() => {
    const abort = new AbortController()
    let timer = 0
    setSample(null)
    setError('')
    async function poll() {
      try {
        const result = await fetch(api.replace(/\/$/,'') + '/raft?node=' + encodeURIComponent(node), {signal:abort.signal})
        const body = await result.json()
        if (!result.ok) throw new Error(body.error || result.statusText)
        if (!abort.signal.aborted) { setSample(body); setMembers(body.members); setAt(Date.now()); setError('') }
      } catch (err) {
        if (!abort.signal.aborted) setError(err instanceof Error ? err.message : 'Request failed')
      } finally {
        if (!abort.signal.aborted) timer = window.setTimeout(poll, interval*1000)
      }
    }
    void poll()
    return () => { abort.abort(); window.clearTimeout(timer) }
  },[api,node,interval])
  const state = sample?.status
  const source = (view === 'elections' ? sample?.elections : sample?.events) ?? []
  const types = Array.from(new Set([...source.map(e=>e.type), ...(kind ? [kind] : [])])).sort()
  const events = source.filter(e => (!kind || e.type === kind) && (!minutes || Date.parse(e.at) >= at - minutes*60000))
  return <>
    <div className="page-heading"><div><h1>Raft consensus</h1><p>{state ? `${state.id} · sampled at ${new Date(at).toLocaleTimeString()}` : 'Waiting for the selected member'}</p></div>
      <div className="raft-filter"><label htmlFor="raft-member">Node</label><select id="raft-member" value={node} onChange={e=>{setNode(e.target.value);setKind('')}}><option value="">Serving node</option>{members.map(id=><option key={id}>{id}</option>)}</select></div></div>
    {error && <p className="record-error" role="alert">{error}{state ? ' · Showing the last sample.' : ''}</p>}
    {state && sample && <>
      <dl className="raft-summary panel">{Object.entries({'Role':state.role,'Term':state.term,'Leader':state.leader_id || '—','Voted for':state.voted_for || '—','Commit index':state.commit_index,'Last applied':state.last_applied,'Last log index':state.last_log_index}).map(([label,value])=><div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
      {state.last_error && <p role="alert" className="record-error">{state.last_error}</p>}
      <section className="panel" aria-label="Raft inspection">
        <div className="explorer-switch raft-switch">{(['events','elections','entries'] as const).map(id=><button key={id} aria-pressed={view===id} onClick={()=>{setView(id);setKind('')}}>{{events:'Protocol events',elections:'Election history',entries:'Replicated log'}[id]}</button>)}</div>
        {view === 'entries' ? <>
          <p className="record-hint">Snapshot through index {sample.snapshot_index}. Showing the newest {(sample.entries ?? []).length} retained entries.</p>
          <div className="raft-scroll"><table className="data-table"><thead><tr>{['Index','Term','Operation','Value bytes','State'].map(h=><th key={h}>{h}</th>)}</tr></thead><tbody>{(sample.entries ?? []).map(entry=><tr key={entry.index}><td>{entry.index}</td><td>{entry.term}</td><td>{entry.operation}</td><td>{entry.value_bytes}</td><td>{entry.index<=state.last_applied?'Applied':entry.index<=state.commit_index?'Committed':'Pending'}</td></tr>)}</tbody></table></div>
        </> : <>
          <div className="raft-filters"><div className="raft-filter"><label htmlFor="raft-kind">Event type</label><select id="raft-kind" value={kind} onChange={e=>setKind(e.target.value)}><option value="">All events</option>{types.map(t=><option key={t}>{t}</option>)}</select></div>
            <div className="raft-filter"><label htmlFor="raft-range">Time range</label><select id="raft-range" value={minutes} onChange={e=>setMinutes(Number(e.target.value))}>{[0,1,5,30].map(v=><option key={v} value={v}>{v ? `Last ${v} min` : 'All retained'}</option>)}</select></div>
            <span>{events.length} events</span></div>
          <div className="raft-scroll"><table className="data-table"><thead><tr>{['Time','Event','Peer','Role','Term','Index','Count','Duration'].map(h=><th key={h}>{h}</th>)}</tr></thead><tbody>{events.map(e=><tr key={e.sequence}><td title={e.at}>{new Date(e.at).toLocaleTimeString()}</td><td>{e.type}</td><td>{e.peer || '—'}</td><td>{e.role}</td><td>{e.term}</td><td>{e.index}</td><td>{e.count ?? '—'}</td><td>{e.duration_ns == null?'—':(e.duration_ns/1e6).toFixed(1)+' ms'}</td></tr>)}</tbody></table></div>
          {!events.length && <p className="record-hint">No retained events match these filters.</p>}
          <p className="record-hint">{view==='elections'?'Latest 32 election and follower transitions since process startup.':'Latest 256 protocol events since process startup. Heartbeats are sampled once per second.'}</p>
        </>}
      </section>
    </>}
  </>
}
