import { lazy, Suspense, useEffect, useState } from 'react'
import { Download } from 'lucide-react'
const ThroughputChart = lazy(() => import('./ThroughputChart'))

type Counts = {requests:number; sql:number; reads:number; writes:number; errors:number}
type Point = Counts & {at:string; seconds:number}
type Window = Counts & {observed_seconds:number; points:Point[]; mean_read_ms:number|null; mean_write_ms:number|null; p50_ms:number|null; p95_ms:number|null; p99_ms:number|null}
type Sample = {
  status:{role:string; term:number; commit_index:number; last_log_index:number}
  resources:{at:string; window:Window; keys:number; disk_bytes:number|null; heap_bytes:number; cpu_percent:number|null; startup_recovery_ms:number; last_election_ms:number|null}
  recent:{sequence:number; at:string; type:string; term:number; index:number}[]
}
type Member = {id:string; sample:Sample|null}
type Cluster = {at:string; observer:string; majority:number; members:Member[]}
type Connection = {api:string; interval:number}

function useMeasurements({api,interval}:Connection, seconds:number) {
  const [cluster,setCluster]=useState<Cluster|null>(null)
  const [error,setError]=useState('')
  useEffect(()=>{
    const controller=new AbortController()
    let timer=0
    setCluster(null)
    setError('')
    async function poll(){
      try {
        const response=await fetch(api.replace(/\/$/,'')+'/performance?seconds='+seconds,{signal:controller.signal})
        const body=await response.json()
        if(!response.ok) throw new Error(body.error || response.statusText)
        if(!controller.signal.aborted){setCluster(body);setError('')}
      } catch(err) {if(!controller.signal.aborted){setError(err instanceof Error?err.message:'Sampling failed');setCluster(null)}}
      finally {if(!controller.signal.aborted) timer=window.setTimeout(poll,interval*1000)}
    }
    void poll()
    return ()=>{controller.abort();window.clearTimeout(timer)}
  },[api,interval,seconds])
  return {cluster,error}
}

function observedLeader(cluster:Cluster) {
  const highest=Math.max(...cluster.members.map(m=>m.sample?.status.term ?? 0))
  const leaders=cluster.members.filter(m=>m.sample?.status.role==='leader' && m.sample.status.term===highest)
  return leaders.length===1?leaders[0]:undefined
}
function num(value:number|null|undefined, unit='') {
  return value == null ? '—' : value.toLocaleString(undefined,{maximumFractionDigits:2})+unit
}
function bytes(value:number|null|undefined) {
  if(value==null) return '—'
  if(value<1024) return num(value,' B')
  if(value<1048576) return num(value/1024,' KiB')
  return num(value/1048576,' MiB')
}
function Stats({values}:{values:Record<string,string>}) {
  return <dl className="raft-summary telemetry-stats panel">{Object.entries(values).map(([key,value])=><div key={key}><dt>{key}</dt><dd>{value}</dd></div>)}</dl>
}
function rate(count:number,seconds:number){return seconds>0 ? count/seconds : 0}
function mean(members:Member[],kind:'read'|'write'){
  let count=0,total=0
  for(const m of members){
    const w=m.sample?.resources.window
    if(!w)continue
    const n=kind==='read'?w.reads:w.writes
    const ms=kind==='read'?w.mean_read_ms:w.mean_write_ms
    if(ms!=null){count+=n;total+=n*ms}
  }
  return count?total/count:null
}

export function ClusterSummary(props:Connection){
  const {cluster,error}=useMeasurements(props,60)
  if(!cluster) return <p role="status">{error || 'Sampling cluster members…'}</p>
  const online=cluster.members.filter(m=>m.sample)
  const leader=observedLeader(cluster)
  const health=online.length<cluster.majority?'Majority unreachable':!leader?'Election or leadership unconfirmed':online.length<cluster.members.length?'Degraded':'Healthy'
  const qps=online.reduce((sum,m)=>{const w=m.sample!.resources.window;return sum+rate(w.sql,w.observed_seconds)},0)
  const recent=online.flatMap(m=>(m.sample!.recent??[]).map(e=>({...e,node:m.id}))).sort((a,b)=>Date.parse(b.at)-Date.parse(a.at)).slice(0,8)
  return <section aria-label="Cluster measurements">
    <div className="overview-meta"><strong>{health}</strong><span>{online.length} online · {cluster.members.length-online.length} unreachable</span><span>Observed by {cluster.observer} at {new Date(cluster.at).toLocaleTimeString()}</span></div>
    <Stats values={{'Leader':leader?.id ?? '—','Current term':online.length?String(Math.max(...online.map(m=>m.sample!.status.term))):'—','Majority reachable':online.length>=cluster.majority?'Yes':'No','Stored keys · leader':num(leader?.sample?.resources.keys),'Database files · leader':bytes(leader?.sample?.resources.disk_bytes),'SQL queries/s':online.length?num(qps):'—','Mean read':num(mean(online,'read'),' ms'),'Mean write':num(mean(online,'write'),' ms')}}/>
    <details className="panel cluster-recent"><summary>Recent cluster events</summary>
      {recent.length?<div className="raft-scroll"><table className="data-table"><thead><tr>{['Time','Node','Event','Term','Log index'].map(h=><th key={h}>{h}</th>)}</tr></thead>
        <tbody>{recent.map(e=><tr key={e.node+'-'+e.sequence}><td>{new Date(e.at).toLocaleTimeString()}</td><td>{e.node}</td><td>{e.type}</td><td>{e.term}</td><td>{e.index}</td></tr>)}</tbody></table></div>:<p className="record-hint">No protocol events in this sample.</p>}
    </details></section>
}

function logLag(m:Member,leader:Member|undefined) {
  return m.sample && leader?.sample && m.sample.status.term===leader.sample.status.term ?
    Math.max(0,leader.sample.status.last_log_index-m.sample.status.last_log_index):null
}

function exportReport(cluster:Cluster,member:Member,seconds:number) {
  if(!member.sample)return
  const r=member.sample.resources
  const w=r.window
  const rows:(string|number|null)[][]=[['node','sample_at','selected_window_s','bucket_at','bucket_s','requests','sql','reads','writes','errors','window_p50_upper_ms','window_p95_upper_ms','window_p99_upper_ms','window_mean_read_ms','window_mean_write_ms','sample_heap_bytes','sample_cpu_pct','sample_disk_bytes','sample_keys','sample_log_lag','startup_recovery_ms','last_election_ms']]
  for(const p of w.points)rows.push([member.id,r.at,seconds,p.at,p.seconds,p.requests,p.sql,p.reads,p.writes,p.errors,w.p50_ms,w.p95_ms,w.p99_ms,w.mean_read_ms,w.mean_write_ms,r.heap_bytes,r.cpu_percent,r.disk_bytes,r.keys,logLag(member,observedLeader(cluster)),r.startup_recovery_ms,r.last_election_ms])
  const csv=rows.map(row=>row.map(v=>'"'+String(v??'').replaceAll('"','""')+'"').join(',')).join('\r\n')
  const url=URL.createObjectURL(new Blob([csv],{type:'text/csv;charset=utf-8'}))
  const a=document.createElement('a');a.href=url;a.download=`nexusdb-performance-${member.id}-${seconds}s.csv`;a.click()
  window.setTimeout(()=>URL.revokeObjectURL(url),0)
}

export default function Performance(props:Connection){
  const [seconds,setSeconds]=useState(60)
  const [selected,setSelected]=useState('')
  const {cluster,error}=useMeasurements(props,seconds)
  const member=cluster?.members.find(m=>m.id===(selected || cluster.observer))
  const r=member?.sample?.resources,w=r?.window
  const chart=w?.points.map(p=>({at:new Date(p.at).toLocaleTimeString(),Reads:rate(p.reads,p.seconds),Writes:rate(p.writes,p.seconds),SQL:rate(p.sql,p.seconds)})) ?? []
  return <>
    <div className="page-heading"><div><h1>Performance</h1><p>{r?`Measured on ${member?.id} at ${new Date(r.at).toLocaleTimeString()}`:'Request throughput, latency and process measurements'}</p></div>
      <button className="button secondary" disabled={!member?.sample} onClick={()=>cluster && member && exportReport(cluster,member,seconds)}><Download size={15}/>Export CSV</button></div>
    <div className="raft-filters"><label htmlFor="performance-member">Node</label><select id="performance-member" value={selected} onChange={e=>setSelected(e.target.value)}><option value="">Serving node</option>{cluster?.members.map(m=><option key={m.id}>{m.id}</option>)}</select>
      <label htmlFor="performance-window">Time range</label><select id="performance-window" value={seconds} onChange={e=>setSeconds(Number(e.target.value))}>{[60,300,900].map(s=><option key={s} value={s}>{s/60} min</option>)}</select></div>
    {error && <p role="alert" className="record-error">{error}</p>}
    {cluster && !member?.sample && <p role="status">No current sample for {member?.id || selected}.</p>}
    {cluster && member && r && w && <>
      <Stats values={{'Read ops/s':num(rate(w.reads,w.observed_seconds)),'Write ops/s':num(rate(w.writes,w.observed_seconds)),'SQL queries/s':num(rate(w.sql,w.observed_seconds)),'Error rate':num(w.requests?100*w.errors/w.requests:null,'%'),'P50 latency':num(w.p50_ms,' ms'),'P95 latency':num(w.p95_ms,' ms'),'P99 latency':num(w.p99_ms,' ms')}}/>
      <section className="panel throughput-panel" aria-label="Request throughput"><div className="panel-heading"><h2>Request throughput</h2><span>operations/s · 5 s buckets</span></div>
        <div className="chart-key"><span>Reads</span><span>Writes</span><span>SQL</span></div>
        <Suspense fallback={<p role="status">Loading chart…</p>}><ThroughputChart chart={chart}/></Suspense></section>
      <Stats values={{'Go heap':bytes(r.heap_bytes),'Process CPU · 1 core = 100%':num(r.cpu_percent,'%'),'Database files':bytes(r.disk_bytes),'Log lag · entries':num(logLag(member,observedLeader(cluster))),'Last election won':num(r.last_election_ms,' ms'),'Startup recovery':num(r.startup_recovery_ms,' ms')}}/>
      <p className="record-hint">{w.requests} requests over {num(w.observed_seconds)} observed seconds. Latency percentiles show histogram upper bounds. SQL includes reads and writes.</p>
    </>}
  </>
}
