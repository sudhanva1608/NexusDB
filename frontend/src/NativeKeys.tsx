import { useEffect, useState } from 'react'

type Operation = { operation: string; key: string; value?: string; after?: string; limit?: number }

async function execute(api: string, command: Operation, signal?: AbortSignal) {
  const response = await fetch(api.replace(/\/$/, '') + '/kv', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(command), signal,
  })
  const result = await response.json()
  if (!response.ok) throw new Error(result.error || response.statusText)
  return (result.rows ?? []) as string[][]
}

const pageSize = 20

export default function NativeKeys({ api }: { api: string }) {
  const [prefix, setPrefix] = useState('')
  const [cursors, setCursors] = useState([''])
  const [keys, setKeys] = useState<string[]>([])
  const [selected, setSelected] = useState<string | null>(null)
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [revision, setRevision] = useState(0)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(false)
  const [listError, setListError] = useState('')
  const [message, setMessage] = useState('')
  const cursor = cursors[cursors.length - 1]

  useEffect(() => {
    const request = new AbortController()
    setKeys([])
    setListError('')
    const timer = window.setTimeout(() => {
      execute(api, { operation: 'KEYS', key: prefix, after: cursor, limit: pageSize + 1 }, request.signal)
        .then(rows => { if (!request.signal.aborted) setKeys(rows.map(row => row[0])) })
        .catch(error => { if (!request.signal.aborted) setListError(error.message) })
    }, 120)
    return () => { window.clearTimeout(timer); request.abort() }
  }, [api, prefix, cursor, revision])

  useEffect(() => {
    if (selected === null) return
    const request = new AbortController()
    setLoading(true)
    setMessage('')
    execute(api, { operation: 'GET', key: selected }, request.signal).then(rows => {
      if (request.signal.aborted) return
      if (!rows.length) throw new Error('This key no longer exists.')
      setKey(selected)
      setValue(rows[0][1])
    }).catch(error => {
      if (!request.signal.aborted) { setMessage(error.message); setSelected(null); setKey(''); setValue('') }
    }).finally(() => { if (!request.signal.aborted) setLoading(false) })
    return () => request.abort()
  }, [api, selected])

  async function mutate(operation: 'SET' | 'DELETE') {
    if (operation === 'DELETE' && !window.confirm(`Delete key "${key}"?`)) return
    setBusy(true)
    setMessage('')
    try {
      await execute(api, { operation, key, ...(operation === 'SET' ? { value } : {}) })
      setRevision(n => n + 1)
      if (operation === 'DELETE') { setSelected(null); setKey(''); setValue(''); setCursors(['']) }
      setMessage(operation === 'SET' ? 'Value committed.' : 'Deletion committed.')
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'Request failed')
    } finally { setBusy(false) }
  }

  return <section aria-label="Native key-value explorer">
    <div className="page-heading"><div><h1>Native keys</h1><p>Browse and edit the cluster’s key-value records.</p></div></div>
    <div className="native-layout panel">
      <div className="native-list">
        <label>Key prefix<input value={prefix} onChange={e => { setPrefix(e.target.value); setCursors(['']) }} /></label>
        {listError && <p role="alert">{listError}</p>}
        <ul>{keys.slice(0, pageSize).map(k => <li key={k}><button disabled={busy} aria-pressed={selected === k} onClick={() => setSelected(k)}>{k}</button></li>)}</ul>
        <div className="native-actions"><button className="button" disabled={cursors.length <= 1} onClick={() => setCursors(cursors.slice(0,-1))}>Previous</button>
          <button className="button" disabled={keys.length <= pageSize} onClick={() => setCursors([...cursors, keys[pageSize - 1]])}>Next</button></div>
      </div>
      <fieldset className="native-record" disabled={busy || loading}>
        <label>Key<input value={key} onChange={e => { setKey(e.target.value); setSelected(null); setMessage('') }} /></label>
        <label htmlFor="native-value">Value</label>
        <textarea id="native-value" value={value} onChange={e => setValue(e.target.value)} rows={8}/>
        <div className="native-actions"><button className="button primary" disabled={!key} onClick={() => void mutate('SET')}>Set value</button>
          <button className="button" disabled={!key} onClick={() => void mutate('DELETE')}>Delete key</button></div>
        <p role="status">{loading ? 'Loading value…' : message}</p>
      </fieldset>
    </div>
  </section>
}
