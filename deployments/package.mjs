// Package the exact working-tree source (including uncommitted release fixes).
// Generated binaries, databases, credentials and dependency trees are excluded.
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'

const roots = new Set(['cmd','internal','frontend','deployments','docs','experiments','.github'])
const top = new Set(['go.mod','go.sum','README.md','DEVELOPMENT.md','AGENTS.md','.gitignore','.dockerignore','docker-compose.yml'])
const files = execFileSync('git',['ls-files','-z','--cached','--others','--exclude-standard'],{encoding:'utf8'}).split('\0').filter(Boolean).filter(p=>roots.has(p.split('/')[0]) || top.has(p)).sort()
if (files.some(p=>/[\r\n]/.test(p))) throw new Error('newline filenames cannot be packaged')
const out=resolve('results',`bundle-${new Date().toISOString().replaceAll(':','-')}`)
mkdirSync(out,{recursive:true})
const hash=data=>createHash('sha256').update(data).digest('hex')
const manifest={created:new Date().toISOString(), revision:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(), workingTreeModified:true, files:files.map(path=>({path,sha256:hash(readFileSync(path))}))}
writeFileSync(resolve(out,'source-manifest.json'),JSON.stringify(manifest,null,2)+'\n')
writeFileSync(resolve(out,'files.txt'),files.join('\n')+'\n')
const archive=resolve(out,'nexusdb-source.tar.gz')
execFileSync('tar',['-czf',archive,'-T',resolve(out,'files.txt')],{stdio:'inherit'})
writeFileSync(resolve(out,'SHA256SUMS'),`${hash(readFileSync(archive))}  nexusdb-source.tar.gz\n${hash(readFileSync(resolve(out,'source-manifest.json')))}  source-manifest.json\n`)
console.log(`Deployment bundle: ${out}`)
