import { useEffect, useRef, useState } from 'react'
import { ArrowUpRight, Plus, RefreshCw, Search, Table2, Terminal } from 'lucide-react'

type Column = { Name: string; Type: string; PrimaryKey: boolean }
type Fields = Record<string, string | null>
type Row = { id: string; version: string; fields: Fields }
type Page = { columns: Column[]; rows: Row[]; next?: string }
type Props = { api: string; tables: string[]; refreshSchema: () => void; openQuery: (table: string) => void }

async function request<T>(api: string, body: object, signal?: AbortSignal): Promise<T> {
  const response = await fetch(api.replace(/\/$/, '') + '/records', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal,
  })
  const result = await response.json()
  if (!response.ok) throw new Error(result.error || response.statusText)
  return result
}

export default function TableExplorer({ api, tables, refreshSchema, openQuery }: Props) {
  const [table, setTable] = useState('')
  return <>
    <div className="page-heading"><div><h1>Data explorer</h1><p>Browse tables and edit their records.</p></div>
      <button className="button secondary" disabled={!table} onClick={() => openQuery(table)}><Terminal size={15}/>Open in query editor</button></div>
    <div className="data-explorer-layout">
      <section className="panel table-list-panel"><div className="panel-heading"><h2>Tables</h2>
        <button className="icon-button" title="Refresh schema" onClick={refreshSchema}><RefreshCw size={14}/></button></div>
        <div className="table-list">{tables.map(name => <button key={name} aria-pressed={table === name} className={`table-list-item ${table === name ? 'active' : ''}`} onClick={() => setTable(name)}>
          <Table2 size={15}/><span>{name}</span><ArrowUpRight size={13}/></button>)}
          {!tables.length && <p className="record-hint">Create a table in the query workspace to browse its records.</p>}</div>
      </section>
      {table && tables.includes(table) ? <Records key={table} api={api} table={table}/> :
        <section className="panel"><p className="record-hint">Choose a table to view its records.</p></section>}
    </div>
  </>
}

function Records({ api, table }: { api: string; table: string }) {
  const [page, setPage] = useState<Page | null>(null)
  const [cursors, setCursors] = useState([''])
  const [limit, setLimit] = useState(10)
  const [search, setSearch] = useState('')
  const [filter, setFilter] = useState('')
  const [revision, setRevision] = useState(0)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [editing, setEditing] = useState<Row | 'new' | null>(null)
  const after = cursors[cursors.length - 1]

  useEffect(() => {
    const controller = new AbortController()
    setPage(null)
    setError('')
    request<Page>(api, { operation: 'list', table, after, limit, search: filter }, controller.signal).then(result => {
      if (controller.signal.aborted) return
      if (!result.rows.length && after) setCursors(current => current.slice(0, -1))
      else setPage(result)
    }).catch(err => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [api, table, after, limit, filter, revision])

  function reload() { setEditing(null); setRevision(n => n + 1) }
  const primary = page?.columns.find(column => column.PrimaryKey)?.Name ?? ''
  return <section className="panel browse-panel" aria-label="Table records">
    <div className="browse-toolbar"><h2>{table}</h2><div className="native-actions">
      <button className="icon-button" title="Reload table" onClick={reload}><RefreshCw size={14}/></button>
      <button className="button primary" disabled={!page} onClick={() => { setEditing('new'); setNotice('') }}><Plus size={14}/>New record</button>
    </div></div>
    <form className="record-search" onSubmit={event => { event.preventDefault(); setFilter(search); setCursors(['']); setEditing(null) }}>
      <label className="search-field"><Search size={14}/><input aria-label="Search records" placeholder="Search all records" value={search} onChange={e => setSearch(e.target.value)}/></label>
      <button className="button secondary">Search</button>
    </form>
    {error && <p role="alert" className="record-error">{error}</p>}
    {notice && <p role="status" className="record-notice">{notice}</p>}
    {!page && !error && <p className="record-hint">Loading records…</p>}
    {page && <>
      <div className="data-table-wrap"><table className="data-table"><thead><tr>{page.columns.map(c => <th key={c.Name}>{c.Name}<small className="column-type">{c.Type}{c.PrimaryKey ? ' · PK' : ''}</small></th>)}<th>Actions</th></tr></thead>
        <tbody>{page.rows.map(row => <tr key={row.id}>{page.columns.map(c => <td key={c.Name}>{row.fields[c.Name] ?? <span className="record-null">NULL</span>}</td>)}
          <td><button className="subtle-button" aria-label={`Edit record ${row.fields[primary]}`} onClick={() => { setEditing(row); setNotice('') }}>Edit</button></td></tr>)}</tbody></table></div>
      {!page.rows.length && <p className="record-hint">{filter ? 'No records match this search.' : 'This table is empty.'}</p>}
      <div className="browse-footer record-pager"><label>Rows per page <select value={limit} onChange={e => { setLimit(Number(e.target.value)); setCursors(['']); setEditing(null) }}>{[10,25,50].map(n => <option key={n}>{n}</option>)}</select></label>
        <div className="native-actions"><button className="button secondary" disabled={cursors.length === 1} onClick={() => { setCursors(c => c.slice(0,-1)); setEditing(null) }}>Previous</button>
          <span>Page {cursors.length}</span><button className="button secondary" disabled={!page.next} onClick={() => { if (page.next) setCursors([...cursors, page.next]); setEditing(null) }}>Next</button></div></div>
      {editing && <RecordForm key={editing === 'new' ? 'new' : editing.id} api={api} table={table} columns={page.columns} row={editing === 'new' ? null : editing}
        onCancel={() => setEditing(null)} onSaved={msg => { setNotice(msg); reload() }}/>}
    </>}
  </section>
}

function RecordForm({ api, table, columns, row, onCancel, onSaved }: {
  api: string; table: string; columns: Column[]; row: Row | null; onCancel: () => void; onSaved: (msg: string) => void
}) {
  const [fields, setFields] = useState<Fields>(() => row ? { ...row.fields } :
    Object.fromEntries(columns.map(c => [c.Name, c.PrimaryKey ? (c.Type === 'BOOLEAN' ? 'false' : '') : null])))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const heading = useRef<HTMLLegendElement>(null)
  useEffect(() => { heading.current?.focus() }, [])
  function change(name: string, value: string | null) { setFields(old => ({ ...old, [name]: value })) }
  async function save(operation: 'insert' | 'update' | 'delete') {
    if (operation === 'delete' && !window.confirm(`Delete record ${row?.fields[columns.find(c => c.PrimaryKey)!.Name]} from ${table}?`)) return
    setBusy(true)
    setError('')
    try {
      const changes = Object.fromEntries(columns.filter(c => !row || (!c.PrimaryKey && row.fields[c.Name] !== fields[c.Name])).map(c => [c.Name,fields[c.Name]]))
      await request(api, { table, operation, id: row?.id, version: row?.version, fields: operation === 'delete' ? undefined : changes })
      onSaved(operation === 'delete' ? 'Record deleted.' : 'Record saved.')
    } catch (err) { setError(err instanceof Error ? err.message : 'Request failed') }
    finally { setBusy(false) }
  }
  const changed = !row || columns.some(c => fields[c.Name] !== row.fields[c.Name])
  return <form className="record-form" onSubmit={e => { e.preventDefault(); void save(row ? 'update' : 'insert') }}>
    <fieldset disabled={busy}><legend tabIndex={-1} ref={heading}>{row ? 'Edit record' : 'New record'}</legend>
      <div className="record-fields">{columns.map(c => {
        const id = 'record-field-' + c.Name
        const disabled = fields[c.Name] === null || Boolean(row && c.PrimaryKey)
        return <div key={c.Name}><label htmlFor={id}>{c.Name} <small>{c.Type}{c.PrimaryKey && ' · PK'}</small></label>
          {c.Type === 'BOOLEAN' ? <select id={id} disabled={disabled} value={fields[c.Name] ?? 'false'} onChange={e => change(c.Name,e.target.value)}><option>false</option><option>true</option></select> :
            c.Type === 'TEXT' ? <textarea id={id} disabled={disabled} value={fields[c.Name] ?? ''} onChange={e => change(c.Name,e.target.value)} rows={2}/> :
            <input id={id} disabled={disabled} required inputMode={c.Type === 'INT' ? 'numeric' : 'decimal'} value={fields[c.Name] ?? ''} onChange={e => change(c.Name,e.target.value)}/>}
          {!c.PrimaryKey && <label className="null-choice"><input type="checkbox" aria-label={`Set ${c.Name} to NULL`} checked={fields[c.Name] === null} onChange={e => change(c.Name,e.target.checked ? null : c.Type === 'BOOLEAN' ? 'false' : '')}/>NULL</label>}
        </div>
      })}</div>
      {error && <p role="alert" className="record-error">{error}</p>}
      <div className="native-actions"><button className="button primary" disabled={!changed}>Save record</button><button type="button" className="button secondary" onClick={onCancel}>Cancel</button>
        {row && <button type="button" className="subtle-button record-delete" onClick={() => void save('delete')}>Delete record</button>}</div>
    </fieldset>
  </form>
}
