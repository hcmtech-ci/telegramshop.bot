// Local-only clean installation and authentication smoke test.
import {mkdtemp, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join, dirname, basename, resolve} from 'node:path';
import {randomBytes} from 'node:crypto';
import {spawn, spawnSync} from 'node:child_process';
import {createServer} from 'node:net';
import assert from 'node:assert/strict';

const binary=process.env.HCM_SMOKE_BINARY;
if(!binary)throw Error('Set HCM_SMOKE_BINARY to the locally built executable');
const base=await mkdtemp(join(tmpdir(),'hcm-release-smoke-'));
const data=join(base,'data'),password=randomBytes(30).toString('hex');
let child;
try {
 const init=spawnSync(binary,['init-databases','--data-dir',data,'--owner','fixture-owner','--telegram-id','901'],{
  input:password+'\n'+password+'\n',encoding:'utf8',timeout:30000,windowsHide:true
 });
 assert.equal(init.status,0,'bootstrap: '+String(init.stderr||'').replaceAll(password,'[redacted]'));
 const socket=createServer();
 await new Promise((r,j)=>socket.once('error',j).listen(0,'127.0.0.1',r));
 const port=socket.address().port;
 await new Promise(r=>socket.close(r));
 const origin='https://admin.fixture.test',url='http://127.0.0.1:'+port;
 child=spawn(binary,['serve'],{windowsHide:true,stdio:'ignore',env:{
  ...process.env,GO_ADMIN_BIND:'127.0.0.1:'+port,ADMIN_WEB_ORIGIN:origin,
  ADMIN_DB_PATH:join(data,'admin.sqlite3'),DB_PATH:join(data,'shop.sqlite3'),
  FERNET_KEY:randomBytes(32).toString('base64').replaceAll('+','-').replaceAll('/','_'),
  GO_ENABLE_FINANCE:'1',GO_ENABLE_TELEGRAM_BOT:'0',BOT_TOKEN:'',
  MINI_APP_ORIGIN:'',GO_TRUSTED_PROXIES:'',GO_PANEL_PRIVATE_CIDRS:'',
  HCM_XUI_SUBSCRIPTION_BASES:''
 }});
 let ready=false;
 for(let i=0;i<150;i++){
  if(child.exitCode!==null)throw Error('service exited before health check');
  try{if((await fetch(url+'/health')).status===204){ready=true;break}}catch{}
  await new Promise(r=>setTimeout(r,100));
 }
 assert(ready,'health');
 assert.equal((await fetch(url+'/api/security')).status,401,'anonymous access');
 const login=async site=>fetch(url+'/login',{method:'POST',headers:{Origin:site},body:new URLSearchParams({username:'fixture-owner',password})});
 assert.equal((await login('https://wrong.fixture.test')).status,403,'origin guard');
 const response=await login(origin);assert.equal(response.status,204,'login');
 const cookie=response.headers.get('set-cookie')?.split(';')[0];assert(cookie,'session cookie');
 const session=await fetch(url+'/api/security',{headers:{Cookie:cookie}});
 assert.equal(session.status,200,'session');
 const {csrf}=await session.json();
 const logout=await fetch(url+'/logout',{method:'POST',headers:{Origin:origin,Cookie:cookie},body:new URLSearchParams({csrf})});
 assert.equal(logout.status,204,'logout');
 assert.equal((await fetch(url+'/api/security',{headers:{Cookie:cookie}})).status,401,'revoked session');
 console.log('Clean bootstrap, migrations, health, origin guard, login and logout passed.');
} finally {
 if(child&&child.exitCode===null){child.kill();await new Promise(r=>child.once('exit',r));}
 const full=resolve(base);
 if(dirname(full)!==resolve(tmpdir())||!basename(full).startsWith('hcm-release-smoke-'))throw Error('Unsafe cleanup path');
 await rm(full,{recursive:true,force:true,maxRetries:5});
}
