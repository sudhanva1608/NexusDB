import { useEffect, useState } from 'react'
import { Download, FlaskConical } from 'lucide-react'

type Member = {id:string;running:boolean;role?:string;term?:number;commit_index:number;applied_index:number;group:number;isolated:boolean;delay_ms:number}
type Scenario = {name:string;initial_leader:string;serving_leader:string;available_ms:number;catchup_ms:number;marker_verified:boolean;minority_outcome?:string}
type Trial = {id:string;completed:number;failures:number;successful_ops_per_second:number;latency:{p50_ms:number;p95_ms:number;p99_ms:number}}
type Report = Trial|Scenario
type State = {cluster:{members:Member[];at:string}|null;history:{at:string;kind:string;node?:string;error?:string}[];latest:Report|null;busy:boolean}
const host='http://127.0.0.1:5180'
const presets:Record<string,number>={'read-heavy':90,'write-heavy':10,'mixed':50,'concurrent':50,'failure-recovery':50}

export default function Laboratory({benchmark}:{benchmark:boolean}) {
  const [state,setState]=useState<State|null>(null)
  const [online,setOnline]=useState(false)
  const [error,setError]=useState('')
  const [running,setRunning]=useState(false)
  const [size,setSize]=useState(3)
  const [node,setNode]=useState('n1')
  const [latency,setLatency]=useState(100)
  const [group,setGroup]=useState<string[]>(['n1'])
  const [clients,setClients]=useState(4)
  const [operations,setOperations]=useState(200)
  const [reads,setReads]=useState(50)
  const [payload,setPayload]=useState(64)
  const [duration,setDuration]=useState(20)
  const [kind,setKind]=useState('mixed')
  const [scenario,setScenario]=useState('leader-crash')
  const [reload,setReload]=useState(0)
  useEffect(()=>{
    const abort=new AbortController()
    let timer=0
    async function poll(){
      try{
        const res=await fetch(host+'/state',{signal:abort.signal})
        if(!res.ok)throw new Error(res.statusText)
        const data=await res.json()
        if(!abort.signal.aborted){setState(data);setOnline(true)}
      }catch{if(!abort.signal.aborted){setOnline(false);setState(null)}}
      finally{if(!abort.signal.aborted)timer=window.setTimeout(poll,1500)}
    }
    void poll()
    return ()=>{abort.abort();window.clearTimeout(timer)}
  },[reload])
  const members=state?.cluster?.members || []
  const busy=running || !!state?.busy
  async function action(label:string,body:Record<string,unknown>){
    if(!window.confirm(label+'? This affects the isolated lab trial.'))return
    setRunning(true);setError('')
    try{
      const response=await fetch(host+'/action',{method:'POST',headers:{'Content-Type':'application/json','X-Nexus-Lab':'1'},body:JSON.stringify({...body,confirm:true})})
      const data=await response.json()
      if(!response.ok)throw new Error(data.error || response.statusText)
    }catch(e){setError(e instanceof Error?e.message:'Request failed')}
    finally{setRunning(false);setReload(i=>i+1)}
  }
  function save(report:Report){
    const url=URL.createObjectURL(new Blob([JSON.stringify(report,null,2)],{type:'application/json'}))
    const a=document.createElement('a');a.href=url;a.download='nexusdb-'+('id' in report?report.id:report.name)+'.json';a.click()
    window.setTimeout(()=>URL.revokeObjectURL(url),0)
  }
  const target=members.find(m=>m.id===node)
  const latest=state?.latest
  return <div className="laboratory">
    <div className="page-heading"><div><h1>{benchmark?'Benchmark laboratory':'Fault laboratory'}</h1><p>Experiments run on a private cluster owned by the local controller.</p></div>
      <span className={'health-pill '+(online?'healthy':'unhealthy')}>{online?'Controller online':'Controller offline'}</span></div>
    {!online && <section className="panel lab-block"><h2>Connect the local controller</h2><p>Build the node and controller from the repository root, then keep the controller running while using the lab.</p>
      <pre>go build -o bin/ ./cmd/nexusdb ./cmd/nexus-controller</pre><pre>./bin/nexus-controller</pre></section>}
    {error && <p role="alert" className="record-error">{error}</p>}
    {online && !state?.cluster && <section className="panel lab-block"><h2>Start a trial</h2><p>Each trial gets new data directories. Closing the trial stops its processes and preserves its reports.</p>
      <label>Cluster size<select value={size} onChange={e=>setSize(Number(e.target.value))}>{[1,3,5].map(n=><option key={n} value={n}>{n} {n===1?'node':'nodes'}</option>)}</select></label>
      <button className="button primary" disabled={busy} onClick={()=>void action('Start '+size+' nodes',{kind:'start',size})}><FlaskConical size={15}/>Start trial</button></section>}
    {!!members.length && <>
      <section className="panel"><div className="panel-heading"><h2>Trial cluster</h2><button className="button secondary" disabled={busy} onClick={()=>void action('Close this trial',{kind:'close'})}>Close trial</button></div>
        <div className="raft-scroll"><table className="data-table"><thead><tr>{['Node','Role','Term','Committed','Applied','Peer links'].map(t=><th key={t}>{t}</th>)}</tr></thead>
        <tbody>{members.map(m=><tr key={m.id}><td>{m.id}</td><td>{m.role || (m.running?'Starting':'Stopped')}</td><td>{m.term??'—'}</td><td>{m.role?m.commit_index:'—'}</td><td>{m.role?m.applied_index:'—'}</td><td>{m.isolated?'Disconnected':m.delay_ms?m.delay_ms+' ms delay':members.some(v=>v.group)?'Group '+(m.group+1):'Connected'}</td></tr>)}</tbody></table></div></section>
      {benchmark?<section className="panel lab-block"><h2>Workload</h2><div className="lab-fields">
        <label>Workload type<select value={kind} onChange={e=>{setKind(e.target.value);setReads(presets[e.target.value])}}>{Object.keys(presets).map(k=><option key={k}>{k}</option>)}</select></label>
        {[[clients,setClients,'Clients',1,32],[operations,setOperations,'Operations',1,5000],[reads,setReads,'Reads (%)',0,100],[payload,setPayload,'Payload bytes',1,4096],[duration,setDuration,'Duration limit (s)',1,120]].map(([v,set,label,min,max])=><label key={String(label)}>{String(label)}<input type="number" value={Number(v)} min={Number(min)} max={Number(max)} onChange={e=>(set as (v:number)=>void)(Number(e.target.value))}/></label>)}
        </div><button className="button primary" disabled={busy} onClick={()=>void action('Run benchmark',{kind:'benchmark',workload:{kind,clients,operations,read_percent:reads,payload_bytes:payload,seconds:duration}})}>Run benchmark</button></section>:
      <><section className="panel lab-block"><h2>Node controls</h2><div className="lab-fields">
        <label>Target node<select value={node} onChange={e=>setNode(e.target.value)}>{members.map(m=><option key={m.id} value={m.id}>{m.id} · {m.role || 'offline'}</option>)}</select></label>
        <label>Connection delay (ms)<input type="number" min={0} max={2000} value={latency} onChange={e=>setLatency(Number(e.target.value))}/></label></div>
        <div className="lab-actions">{[['stop','Stop node'],['restart','Restart node'],['disconnect','Disconnect node'],['reconnect','Reconnect node'],['latency','Apply delay']].map(([kind,label])=><button className="button secondary" key={kind} disabled={busy || !target || (kind==='stop' && !target.running)} onClick={()=>void action(label+' '+node,{kind,node,delay_ms:kind==='latency'?latency:0})}>{label}</button>)}</div></section>
      <section className="panel lab-block"><h2>Network partition</h2><p>Select members for one side. The remaining members form the other side.</p>
        <div className="lab-actions">{members.map(m=><label key={m.id}><input type="checkbox" checked={group.includes(m.id)} onChange={e=>setGroup(g=>e.target.checked?[...g,m.id]:g.filter(n=>n!==m.id))}/> {m.id}</label>)}</div>
        <div className="lab-actions"><button className="button secondary" disabled={busy || !group.length || group.length>=members.length} onClick={()=>void action('Partition the trial network',{kind:'partition',group})}>Partition network</button>
        <button className="button secondary" disabled={busy} onClick={()=>void action('Restore all peer links',{kind:'restore-network'})}>Restore network</button></div></section>
      <section className="panel lab-block"><h2>Failure scenario</h2><label htmlFor="lab-scenario">Scenario</label><select id="lab-scenario" value={scenario} onChange={e=>setScenario(e.target.value)}><option value="leader-crash">Crash and restart the leader</option><option value="leader-partition">Isolate and rejoin the leader</option></select>
        <button className="button primary" disabled={busy || members.length<3} onClick={()=>void action('Run '+scenario,{kind:'scenario',name:scenario})}>Run scenario</button></section></>}
    </>}
    {busy && <p role="status">Lab action in progress…</p>}
    {latest && <section className="panel lab-block"><div className="panel-heading"><h2>Latest report</h2><button className="button secondary" onClick={()=>save(latest)}><Download size={14}/>Export JSON</button></div>
      <dl className="raft-summary telemetry-stats">{Object.entries('id' in latest?{'Completed':latest.completed,'Errors':latest.failures,'Successful ops/s':latest.successful_ops_per_second.toFixed(2),'P50':latest.latency.p50_ms.toFixed(2)+' ms','P95':latest.latency.p95_ms.toFixed(2)+' ms','P99':latest.latency.p99_ms.toFixed(2)+' ms'}:{'First leader':latest.initial_leader,'Recovered leader':latest.serving_leader,'Verified read after fault':latest.available_ms+' ms','Follower catch-up':latest.catchup_ms+' ms','Committed marker':latest.marker_verified?'Verified':'Unavailable'}).map(([label,v])=><div key={label}><dt>{label}</dt><dd>{v}</dd></div>)}</dl>
      {'minority_outcome' in latest && <p>{latest.minority_outcome}</p>}</section>}
    {!!state?.history.length && <details className="panel lab-block"><summary>Controller activity</summary>{state.history.slice().reverse().map((item,i)=><p key={i}><time>{new Date(item.at).toLocaleTimeString()}</time> · {item.kind} {item.node} {item.error}</p>)}</details>}
  </div>
}
