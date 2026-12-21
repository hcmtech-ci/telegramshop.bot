// Prepare a reviewable source archive without committing, pushing or deploying.
import {execFileSync, spawnSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {createReadStream, existsSync, lstatSync, mkdirSync, writeFileSync} from 'node:fs';
import {resolve, relative, isAbsolute, extname, basename, sep} from 'node:path';

const root = execFileSync('git', ['rev-parse','--show-toplevel'], {encoding:'utf8'}).trim();
if (!process.argv[2]) throw Error('Provide a new output directory outside the repository');
const output = resolve(process.argv[2]);
const rel = relative(root, output);
if (!rel || (!rel.startsWith('..'+sep) && rel !== '..' && !isAbsolute(rel)))
  throw Error('Output must be outside the repository');
if (existsSync(output)) throw Error('Output directory already exists');
const roots = new Set(['app','scripts','tests','deploy','migration','.github']);
const top = new Set(['README.md','INSTALL.md','AGENTS.md','.gitignore','.dockerignore','Dockerfile',
  'deploy/security-static-findings.csv',
  'migration/go-prototype/Dockerfile','migration/go-prototype/.dockerignore','migration/go-prototype/.env.hcm.example',
  'compose.yaml','install.sh','install-python.sh','requirements.txt','run.py','bot.py',
  '.env.example','.env.compose.example','.env.compose-owner.example']);
const extensions = new Set(['.go','.mod','.sum','.sql','.py','.mjs','.js','.css','.html',
  '.md','.sh','.service','.template','.yaml','.yml','.json','.txt','.toml',
  '.path','.ps1','.svg','.png','.jpg','.jpeg','.webp','.woff','.woff2']);
const files = [...new Set(execFileSync('git',['ls-files','--cached','--others','--exclude-standard','-z'],
  {cwd:root,maxBuffer:64*1024*1024}).toString().split('\0').filter(Boolean))].sort();
const included=[], excluded=[];
for (const path of files) {
  const parts=path.split('/'), name=basename(path);
  const publicSigningAsset = path === 'deploy/publication/release-public.pem' || path === 'deploy/publication/release-key.sha256';
  let reason='';
  if (!(top.has(path) || (roots.has(parts[0]) &&
      (publicSigningAsset || extensions.has(extname(name).toLowerCase()) || /^(LICENSE|NOTICE)(\..*)?$/i.test(name)))))
    reason='outside source allowlist';
  if (parts.some(p=>p.startsWith('.') && p!=='.github') && !top.has(path))
    reason='hidden path';
  if (/(?:^|\/)(?:node_modules|__pycache__|vendor|build|dist|backups)(?:\/|$)/i.test(path) ||
      /(?:\.sqlite3?(?:-wal|-shm)?|\.db(?:-wal|-shm)?|\.pem|\.key|\.p12|\.pfx|\.enc|\.bak|\.log)$/i.test(name))
    if (!publicSigningAsset) reason='runtime or sensitive file';
  const full=resolve(root,path);
  if (!reason) {
    if (!existsSync(full)) reason='missing from working tree';
    else {
      const st=lstatSync(full);
      if (!st.isFile() || st.isSymbolicLink() || st.size>8*1024*1024) reason='link or large file';
    }
  }
  if (reason) { excluded.push({path,reason}); continue; }
  if (/^[-\r\n]/.test(path) || /[\r\n]/.test(path)) throw Error('Unsafe filename');
  const hash=createHash('sha256');
  for await (const chunk of createReadStream(full)) hash.update(chunk);
  included.push({path,sha256:hash.digest('hex')});
}
mkdirSync(output,{mode:0o700});
writeFileSync(resolve(output,'files.txt'),included.map(x=>x.path).join('\n')+'\n',{mode:0o600});
writeFileSync(resolve(output,'manifest.json'),JSON.stringify({included,excluded},null,2)+'\n',{mode:0o600});
const archive=resolve(output,'hcm-source-review.tar.gz');
const tar=spawnSync('tar',['-czf','hcm-source-review.tar.gz','-C',root,'-T',resolve(output,'files.txt')],{cwd:output,stdio:'inherit'});
if(tar.status!==0) throw Error('Archive creation failed; inspect the output directory');
const hash=createHash('sha256');
for await (const chunk of createReadStream(archive)) hash.update(chunk);
writeFileSync(resolve(output,'archive.sha256'),hash.digest('hex')+'  hcm-source-review.tar.gz\n',{mode:0o600});
console.log(JSON.stringify({included:included.length,excluded:excluded.length,output}));
