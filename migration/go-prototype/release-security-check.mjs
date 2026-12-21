// Read-only pattern scan. Never prints matched values.
import {spawnSync} from 'node:child_process';
import {readFileSync, lstatSync} from 'node:fs';
import {resolve} from 'node:path';

let cwd;
function git(args,input){
 const r=spawnSync('git',args,{cwd,input,maxBuffer:128*1024*1024});
 if(r.status!==0)throw Error('Git inventory failed');
 return r.stdout;
}
const root=git(['rev-parse','--show-toplevel']).toString().trim();
cwd=root;
const signatures=[
 ['private-key',/-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----/],
 ['telegram-token',/\b\d{8,12}:[A-Za-z0-9_-]{30,45}\b/],
 ['github-token',/\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})\b/],
 ['aws-access-key',/\b(?:AKIA|ASIA)[A-Z0-9]{16}\b/],
 ['credential-url',/https?:\/\/[^\s/:@]+:[^\s/@]+@/i],
 ['google-api-key',/\bAIza[0-9A-Za-z_-]{35}\b/],
 ['slack-token',/\bxox[baprs]-[A-Za-z0-9-]{20,}\b/],
 ['stripe-live-key',/\b(?:sk|rk)_live_[A-Za-z0-9]{16,}\b/],
 ['assigned-secret',/(?:password|api[_-]?token|secret[_-]?key|fernet[_-]?key)\s*[:=]\s*["'][^"'\s]{16,}["']/i]
];
const findings=[];let working=0,history=0,skipped=0,binary=0;
function scan(buf,scope,path){
 const hasNull=buf.includes(0);
 if(hasNull)binary++;
 const texts=[buf.toString('utf8')];
 if(hasNull)texts.push(buf.toString('utf16le'));
 for(const [type,pattern] of signatures)if(texts.some(text=>pattern.test(text)))findings.push({scope,path,type});
}
const paths=git(['ls-files','--cached','--others','--exclude-standard','-z']).toString().split('\0').filter(Boolean);
const ignored=git(['ls-files','--others','--ignored','--exclude-standard','-z']).toString().split('\0').filter(Boolean);
const sensitiveNames=[...new Set([...paths,...ignored])].filter(path =>
 /(?:^|\/)(?:\.env(?:\.[^/]*)?|id_(?:rsa|ed25519|ecdsa)|credentials(?:\.[^/]*)?|.*\.(?:pem|key|p12|pfx|sqlite3?(?:-wal|-shm)?|db(?:-wal|-shm)?|enc|bak))$/i.test(path));
for(const path of sensitiveNames.filter(path=>ignored.includes(path))){
 try{
  const full=resolve(root,path), stat=lstatSync(full);
  if(stat.isFile()&&stat.size<=2*1024*1024&&!/\.(?:sqlite3?|db|enc|bak|p12|pfx)$/i.test(path))
   scan(readFileSync(full),'ignored-sensitive',path);
 }catch{skipped++;}
}
for(const path of new Set(paths)){
 try{const full=resolve(root,path),s=lstatSync(full);if(!s.isFile()||s.size>8*1024*1024){skipped++;continue}
 scan(readFileSync(full),'working-tree',path);working++;
 }catch{skipped++}
}
const objects=git(['rev-list','--objects','--all']).toString().split('\n').filter(Boolean);
const entries=objects.map(line=>{const i=line.indexOf(' ');return {hash:i<0?line:line.slice(0,i),path:i<0?'':line.slice(i+1)}});
const checks=git(['cat-file','--batch-check=%(objectname) %(objecttype) %(objectsize)'],entries.map(e=>e.hash).join('\n')+'\n').toString().trim().split('\n');
for(let i=0;i<checks.length;i++){
 const [hash,type,size]=checks[i].split(' ');
 if(type!=='blob')continue;
 if(Number(size)>8*1024*1024){skipped++;continue}
 scan(git(['cat-file','blob',hash]),'history',entries[i].path||hash);history++;
}
console.log(JSON.stringify({workingFiles:working,historyBlobs:history,binaryScanned:binary,skipped,
 ignoredFiles:ignored.length,sensitiveNames,findings},null,2));
// Findings require human review; known test literals may match.
if(findings.length)process.exitCode=1;
