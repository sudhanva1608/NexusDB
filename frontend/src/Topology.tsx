import { useEffect, useState } from 'react'
import { Background, Controls, MarkerType, Position, ReactFlow } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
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
  const highestTerm = Math.max(0,...(sample?.members.map(m=>m.status?.term ?? 0) ?? []))
  const leaders = sample?.members.filter(m=>m.online && m.status?.role==='leader' && m.status.term===highestTerm) ?? []
  const leader = leaders.length===1 ? leaders[0] : undefined
  const others = sample?.members.filter(m=>m.id!==leader?.id) ?? []
  const nodes = (sample?.members ?? []).map(m=>{
    const index = others.indexOf(m)
    const position = leader ? (m.id===leader.id ? {x:0,y:Math.max(0,others.length-1)*46} : {x:300,y:index*92}) : {x:(index%3)*200,y:Math.floor(index/3)*92}
    return {id:m.id,position,sourcePosition:Position.Right,targetPosition:Position.Left,
      className:'member-graph-node'+(member?.id===m.id?' selected-member':''),
      data:{label:<button className="graph-member" aria-pressed={member?.id===m.id} onClick={()=>setSelected(m.id)}>
        <Database size={18}/><strong>{m.id}</strong><span>{m.online ? m.status?.role : 'Unreachable'}</span>
      </button>}}
  })
  const edges = others.filter(m=>leader && m.online && m.status?.leader_id===leader.id && m.status?.term===leader.status?.term).map(m=>({
    id:leader!.id+'-'+m.id,source:leader!.id,target:m.id,markerEnd:{type:MarkerType.ArrowClosed,color:'var(--accent)'},style:{stroke:'var(--accent)',strokeWidth:2}
  }))
  return <>
    <div className="page-heading"><div><h1>Cluster topology</h1><p>{sample ? `Observed by ${sample.observer} at ${new Date(sample.at).toLocaleTimeString()}` : 'Waiting for the first cluster sample'}</p></div></div>
    {sample && <section className="panel">
      <div className="panel-heading"><h2>{sample.reachable} of {sample.members.length} nodes reachable</h2><span>{live ? 'Live' : 'Reconnecting'}</span></div>
      <div className="topology-nodes topology-graph" aria-label="Observed replication relationships">
        <ReactFlow nodes={nodes} edges={edges} nodesDraggable={false} nodesConnectable={false}
          nodesFocusable={false} edgesFocusable={false} elementsSelectable={false} fitView minZoom={0.25} maxZoom={2}
          onNodeClick={(_,node)=>setSelected(node.id)}><Background color="var(--border)"/><Controls showInteractive={false}/></ReactFlow>
      </div>
      {member && <div className="topology-detail"><h2>{member.id}</h2><p>{member.address}</p><dl>
        {Object.entries({'Election term':member.status?.term,'Commit index':member.status?.commit_index,'Last applied':member.status?.last_applied,'Log index':member.status?.last_log_index,'Entries behind leader':leader?.status && member.status?.term===leader.status.term ? Math.max(0,leader.status.last_log_index-member.status.last_log_index) : undefined}).map(([key,value])=><div key={key}><dt>{key}</dt><dd>{value ?? '—'}</dd></div>)}
      </dl><p><Radio size={14}/> A majority requires {sample.majority} members.</p></div>}
    </section>}
  </>
}
