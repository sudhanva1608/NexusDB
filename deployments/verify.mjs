// Run against the local Compose deployment only. Test names are unique; no
// existing rows or volumes are removed. Requires Node.js 24 and Docker Compose.
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { execFileSync, spawnSync } from 'node:child_process'
import { mkdirSync, writeFileSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const five = process.argv.includes('--five')
const backup = process.argv.includes('--backup-restore')
const file = five ? 'deployments/compose.five.yml' : 'docker-compose.yml'
const base = `http://127.0.0.1:${five ? 5175 : 5174}/api`
const size = five ? 5 : 3
const members = Array.from({length:size}, (_, i) => `n${i+1}`)
const suffix = randomUUID().replaceAll('-', '')
const table = `release_${suffix}`
const key = `release/${suffix}`
const value = `persisted-${suffix}`
const report = { started:new Date().toISOString(), size, steps:[], status:'running' }
const directory = resolve('results', `release-${suffix}`)
mkdirSync(directory, {recursive:true})
const checkpoint = () => writeFileSync(resolve(directory,'verification.json'), JSON.stringify(report,null,2)+'\n')
checkpoint()
function compose(args, project) {
  return execFileSync('docker', ['compose','-f',file,...(project ? ['-p',project] : []),...args], {encoding:'utf8',timeout:120000,stdio:['ignore','pipe','pipe']}).trim()
}
async function request(path, body) {
  const r = await fetch(base+path, {method:body ? 'POST':'GET', headers:body ? {'Content-Type':'application/json'}:{}, body:body ? JSON.stringify(body):undefined, signal:AbortSignal.timeout(10000)})
  const text = await r.text()
  if (!r.ok) throw new Error(`HTTP ${r.status} ${path}: ${text}`)
  return JSON.parse(text)
}
async function waitFor(label, check, timeout=60000) {
  const end = Date.now()+timeout
  let error
  do {
    try { const result=await check(); if (result) return result } catch (e) { error=e }
    await new Promise(resolve=>setTimeout(resolve,500))
  } while (Date.now()<end)
  throw new Error(`${label} timed out: ${error?.message || 'condition not met'}`)
}
async function cluster(exclude) {
  return waitFor('cluster readiness', async()=>{
    const c=await request('/cluster')
    const online=c.members.filter(m=>m.online && m.id!==exclude)
    if (online.length !== size-(exclude ? 1:0) || online.some(m=>m.status?.last_error)) return false
    const leaders=online.filter(m=>m.status?.role==='leader')
    if (leaders.length!==1) return false
    const leader=leaders[0]
    if (online.some(m=>m.status.term!==leader.status.term || m.status.leader_id!==leader.id)) return false
    return leader.id
  })
}
const sql = query => request('/query',{query})
const native = (operation, extra={}) => request('/kv',{operation,key,...extra})
async function verifyValues() {
  assert.deepEqual((await sql(`SELECT value FROM ${table} WHERE id = 1`)).rows, [[value]])
  assert.deepEqual((await native('GET')).rows, [[key,value]])
}
function step(name) { report.steps.push({name,at:new Date().toISOString()}); checkpoint(); console.log(`PASS ${name}`) }
let restoreProject
try {
  assert.equal(compose(['ps','--status','running','--services']).split(/\r?\n/).length,size+1,'start the complete deployment before verification')
  const leader=await cluster()
  await sql(`CREATE TABLE ${table} (id INT PRIMARY KEY, value TEXT)`)
  await sql(`INSERT INTO ${table} VALUES (1, '${value}')`)
  await native('SET',{value})
  await verifyValues()
  step('SQL and native write/read')
  compose(['stop',leader])
  const replacement=await cluster(leader)
  assert.notEqual(replacement,leader)
  await verifyValues()
  step('leader stop and majority recovery')
  compose(['start',leader])
  await cluster()
  await verifyValues()
  step('restarted member rejoins')
  compose(['stop'])
  if (backup) {
    // All members are stopped: capture a coherent set of complete per-node
    // directories, including WAL, Raft state/log and snapshots. Preserve uid.
    for (const member of members) {
      const id=compose(['ps','-a','-q',member])
      const archive=execFileSync('docker',['cp',`${id}:/data/.`,'-'],{timeout:30000,maxBuffer:256<<20})
      writeFileSync(resolve(directory,`${member}.tar`),archive)
    }
    step('offline per-member backup')
    restoreProject=`nexusdb-restore-${suffix.slice(0,12)}`
    compose(['create','--no-build'],restoreProject)
    for (const member of members) {
      const id=compose(['ps','-a','-q',member],restoreProject)
      const copied=spawnSync('docker',['cp','-a','-',`${id}:/data`],{input:readFileSync(resolve(directory,`${member}.tar`)),timeout:30000,encoding:'utf8'})
      if (copied.error || copied.status!==0) throw copied.error || new Error(copied.stderr)
    }
    compose(['start'],restoreProject)
    await cluster()
    await verifyValues()
    step('backup restored into fresh volumes')
    compose(['stop'],restoreProject)
    // Retain the stopped restore deployment and archives for inspection.
    report.restoreProject=restoreProject
  }
  compose(['start'])
  await cluster()
  await verifyValues()
  step('complete cluster restart preserves acknowledged data')
  await sql(`DROP TABLE ${table}`)
  await native('DELETE')
  report.status='passed'
} catch (error) {
  report.status='failed'
  report.error=error.stack
  try { writeFileSync(resolve(directory,'compose.log'),compose(['logs','--no-color','--tail','100'])) } catch {}
  console.error(error)
  process.exitCode=1
} finally {
  // Restore availability even if a check fails, without deleting retained data.
  if (restoreProject) { try { compose(['stop'],restoreProject) } catch {} }
  try { compose(['start']) } catch (error) { console.error(error.message); process.exitCode=1; report.status='failed' }
  report.finished=new Date().toISOString()
  checkpoint()
  console.log(`Evidence: ${directory}`)
}
