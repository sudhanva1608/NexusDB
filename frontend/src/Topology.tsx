import { useEffect, useState } from 'react'
import { Database, Radio } from 'lucide-react'

type Member = {
  id: string; online: boolean; address: string
  status?: { role: string; term: number; leader_id?: string; commit_index: number; last_applied: number; last_log_index: number }
}
type Sample = { at: string; observer: string; majority: number; reachable: number; members: Member[] }

export default function Topology({ api }: { api: string }) {
  const [sample, setSample] = useState<Sample | null>(null)
  const [live, setLive] = useState(false)
  const [selected, setSelected] = useState('')
  useEffect(() => {
    setSample(null)
    setLive(false)
    const source = new EventSource(api.replace(/\/$/, '') + '/cluster/stream')
    source.addEventListener('cluster', (event) => {
      const next: Sample = JSON.parse(event.data)
      setSample(next)
      setLive(true)
    })
    source.onerror = () => setLive(false)
    return () => source.close()
  }, [api])
  const member = sample?.members.find(m => m.id === selected) ?? sample?.members.find(m => m.status?.role === 'leader') ?? sample?.members[0]
  const leader = sample?.members.find(m => m.status?.role === 'leader' && m.status?.term === member?.status?.term)
  return <>
    <div className="page-heading"><div><h1>Cluster topology</h1><p>{sample ? `Observed by ${sample.observer} at ${new Date(sample.at).toLocaleTimeString()}` : 'Waiting for the first cluster sample'}</p></div></div>
    {sample && <section className="panel">
      <div className="panel-heading"><h2>{sample.reachable} of {sample.members.length} nodes reachable</h2><span>{live ? 'Live' : 'Reconnecting'}</span></div>
      <div className="topology-nodes">{sample.members.map(m => <button key={m.id} aria-pressed={member?.id === m.id} onClick={() => setSelected(m.id)}>
        <Database size={22}/><strong>{m.id}</strong><span>{m.online ? m.status?.role : 'Unreachable'}</span>
        {m.status?.leader_id && m.status.role !== 'leader' && <small>Leader · {m.status.leader_id}</small>}
      </button>)}</div>
      {member && <div className="topology-detail"><h2>{member.id}</h2><p>{member.address}</p><dl>
        {Object.entries({'Election term':member.status?.term,'Commit index':member.status?.commit_index,'Last applied':member.status?.last_applied,'Log index':member.status?.last_log_index,'Entries behind leader':leader?.status && member.status ? Math.max(0,leader.status.last_log_index-member.status.last_log_index) : undefined}).map(([key,value])=><div key={key}><dt>{key}</dt><dd>{value ?? '—'}</dd></div>)}
      </dl><p><Radio size={14}/> A majority requires {sample.majority} members.</p></div>}
    </section>}
  </>
}
