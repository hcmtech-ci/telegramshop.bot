import {request} from './api.js';
import {element as el} from './components.js';
import {button} from './buttons.js';
import {iconNode} from './icons.js';
import {confirmDialog} from './components.js';

function dialog(title,icon,trigger){
 const d=el('dialog','','release-dialog'),h=el('h2',title),header=el('div','','release-heading');
 h.id='release-'+crypto.randomUUID();d.setAttribute('aria-labelledby',h.id);
 const close=button('Close',{variant:'ghost'});close.className='release-close';close.setAttribute('aria-label','Close');close.replaceChildren(iconNode('close'));close.onclick=()=>d.close();
 header.append(iconNode(icon),h,close);const body=el('div','','release-body'),footer=el('div','','release-footer');
 d.append(header,body,footer);document.body.append(d);
 d.addEventListener('close',()=>{d.remove();trigger?.focus()},{once:true});d.showModal();return {d,body,footer};
}
function action(label,icon,fn,kind='secondary'){
 const b=button(label,{variant:kind});b.type='button';b.prepend(iconNode(icon));b.onclick=fn;return b;
}
function checkedTime(value){const n=Number(value);if(!Number.isFinite(n)||n<=0)return 'Unavailable';const d=new Date(n<1e12?n*1000:n);return Number.isNaN(d.getTime())?'Unavailable':new Intl.DateTimeFormat(undefined,{dateStyle:'medium',timeStyle:'short'}).format(d)}
function tile(label,value){
 const t=el('div','','release-tile');t.append(el('small',label),el('strong',String(value??'Unavailable')));return t;
}
function badge(text,state){const b=el('span',text,'release-badge');b.dataset.state=state;return b}
const post=(url,body,session)=>request(url,{method:'POST',body,csrf:session.csrf,timeout:20000});

async function verify(session){
 const {d,body,footer}=dialog('Verify your session','security');
 const form=el('form','','vpn-form'),pw=el('input'),factor=el('input'),pl=el('label','Password'),fl=el('label','Authenticator or recovery code (if enabled)'),error=el('p','','vpn-form-error');
 pw.type='password';pw.autocomplete='current-password';pw.required=true;factor.autocomplete='one-time-code';pl.append(pw);fl.append(factor);
 const submit=button('Verify',{variant:'primary'});submit.type='submit';form.append(pl,fl,submit,error);body.append(form);footer.remove();
 const cancel=button('Cancel',{variant:'secondary'});cancel.onclick=()=>d.close();footer.remove();form.append(cancel);
 return new Promise(resolve=>{let ok=false;d.addEventListener('close',()=>{pw.value='';factor.value='';resolve(ok)},{once:true});
  form.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;submit.disabled=true;
   try{await post('/api/security/reauthenticate',{password:pw.value,factor:factor.value},session);session.csrf=(await request('/api/console/session')).csrf;ok=true;d.close()}
   catch{error.textContent='Verification failed.';pw.value='';factor.value=''}finally{submit.disabled=false}};
 });
}
export function openReleaseCenter(session,trigger){
 const {d,body,footer}=dialog('Software Update','layers',trigger);
 d.classList.add('update-center');footer.classList.add('update-toolbar');
 const content=el('div','','release-content'),status=el('p','','muted update-status');
 status.setAttribute('role','status');body.append(content,status);
 let release=null,worker={ready:false},busy=false,timer,hintTimer;
 const infoTile=(label,value,icon,tone)=>{
  const t=el('div','','release-tile update-tile'),labelRow=el('small','','update-tile-label');
  t.dataset.tone=tone;labelRow.append(iconNode(icon),el('span',label));t.append(labelRow,el('strong',String(value??'Unavailable')));return t;
 };
 const render=()=>{
  if(!release)return;const s=release;content.replaceChildren();
  const state=badge(s.state==='available'?'Update available':s.state==='current'?'Up to date':s.state==='older'?'Installed version is newer':s.state==='not_checked'?'Automatic checks off':'Release information unavailable',s.state);
  if(s.state==='available'||s.state==='unavailable')state.prepend(iconNode('warning'));
  const grid=el('div','','release-grid update-tiles');
  grid.append(infoTile('Installed',s.current,'monitor','teal'),infoTile('Latest',s.latest,'download','blue'),
   infoTile('Channel','Stable','layers','purple'),infoTile('Signature',s.latest?'Verified':'Unavailable','security',s.latest?'green':'gray'));
  content.append(state,grid,el('p','Last checked · '+checkedTime(s.checked),'muted update-checked'));
  if(s.notes){const notes=el('details','','update-notes');notes.append(el('summary','Release notes'),el('p',s.notes,'release-notes'));content.append(notes)}
  if(s.state==='unavailable')content.append(el('p','Trusted release feed or verification unavailable.','muted update-warning'));
  if(worker.progress&&worker.progress.state!=='idle')content.append(el('p','Installation · '+(worker.progress.message||worker.progress.state),'muted update-warning'));
  if(!worker.ready){const warning=el('p','','muted update-warning');warning.append(iconNode('warning'),'Update worker not configured');content.append(warning)}
  update.disabled=busy||!worker.ready||s.state!=='available'||worker.progress?.state==='working';
  rollback.disabled=busy||!worker.ready||worker.progress?.state!=='completed'||!worker.progress?.previous;
 };
 const refreshWorker=async()=>{try{worker=await request('/api/console/releases/worker')}catch{worker={ready:false}}};
 const load=async force=>{if(busy)return;busy=true;check.disabled=true;status.textContent='Checking…';
  try{release=force?await post('/api/console/releases/check',{},session):await request('/api/console/releases',{timeout:20000});await refreshWorker();status.textContent=''}
  catch{status.textContent='Unable to check releases. Owner access is required.'}finally{busy=false;check.disabled=false;render()}};
 const submitJob=async(actionName,version)=>{
  if(busy||!version)return;
  if(!await confirmDialog(actionName==='update'?'Install verified update?':'Roll back to previous version?','The HCM service will restart. A verified backup is required.'))return;
  busy=true;render();try{
   if(!await verify(session))return;
   await post('/api/console/releases/job',{action:actionName,version},session);
   status.textContent='Request submitted. Checking service status…';
   let attempts=0;const poll=async()=>{if(!d.open||++attempts>90)return;
    try{await refreshWorker();render();if(worker.progress?.version===version&&worker.progress.state!=='working'){status.textContent='Update status: '+worker.progress.state;return}}catch{}
    timer=setTimeout(poll,4000)};
   timer=setTimeout(poll,4000);
  }catch{status.textContent='Request could not be confirmed. Check status before retrying.'}finally{busy=false;render()}
 };
 const check=action('Check updates','refresh',()=>load(true)),update=action('Update now','download',()=>submitJob('update',release?.latest),'primary'),
 rollback=action('Rollback','reset',()=>submitJob('rollback',worker.progress?.previous)),settings=action('Settings','systemGroup',async()=>{
  const {d:sd,body:sb,footer:sf}=dialog('Update settings','systemGroup',settings);
  try{const p=await request('/api/console/releases/settings');
   const auto=el('input'),notify=el('input');auto.type=notify.type='checkbox';auto.checked=p.automatic_check;notify.checked=p.notify_owner;
   const al=el('label','Automatic update checks '),nl=el('label','Notify Owner ');al.append(auto);nl.append(notify);
   sb.append(al,nl,tile('Channel','Stable'),tile('Installation schedule','Manual'));
   const save=action('Save','save',async()=>{save.disabled=true;try{if(!await verify(session))return;
    await post('/api/console/releases/settings',{settings:JSON.stringify({...p,automatic_check:auto.checked,notify_owner:notify.checked})},session);sd.close();await load(false)
   }catch{sb.append(el('p','Unable to save settings.','vpn-form-error'))}finally{save.disabled=false}},'primary');
   sf.append(action('Cancel','close',()=>sd.close()),save);
  }catch{sb.append(el('p','Settings unavailable.'))}
 }),history=action('History','history',async()=>{
  const {d:hd,body:hb,footer:hf}=dialog('Update history','history',history);
  hf.append(action('Close','close',()=>hd.close()));
  try{const rows=await request('/api/console/releases/history');if(!rows.length)hb.append(el('p','No update records.'));
   for(const row of rows)hb.append(tile(new Date(row.at*1000).toLocaleString(),row.action+' · '+row.target))
  }catch{hb.append(el('p','History unavailable.'))}
 });
 const system=action('System information','information',e=>openSystemInfo(e.currentTarget));
 const tools=[[check,'Check updates','refresh','blue'],[update,'Update now','download','teal'],
  [settings,'Settings','systemGroup','gray'],[history,'History','history','purple'],
  [rollback,'Rollback','reset','amber'],[system,'System information','information','cyan']];
 const hint=el('div','','update-mobile-hint');hint.setAttribute('role','status');hint.hidden=true;
 const showHint=label=>{hint.textContent=label;hint.hidden=false;clearTimeout(hintTimer);hintTimer=setTimeout(()=>{hint.hidden=true},2200)};
 for(const [b,label,icon,tone] of tools){
  b.className='update-tool';b.dataset.tool=tone;b.setAttribute('aria-label',label);b.replaceChildren(iconNode(icon));
  const wrap=el('span','','update-tool-wrap');wrap.dataset.hint=label;
  let hold,held=false;
  wrap.addEventListener('pointerdown',e=>{if(e.pointerType==='touch'){held=false;hold=setTimeout(()=>{held=true;showHint(label)},500)}});
  for(const type of ['pointerup','pointercancel','pointerleave'])wrap.addEventListener(type,()=>clearTimeout(hold));
  wrap.addEventListener('click',e=>{if(held){e.preventDefault();e.stopImmediatePropagation();held=false}else if(matchMedia('(hover:none)').matches)showHint(label)},true);
  wrap.append(b);footer.append(wrap);
 }
 body.append(hint);
 update.disabled=rollback.disabled=true;
 d.addEventListener('close',()=>{clearTimeout(timer);clearTimeout(hintTimer)},{once:true});load(false);
}
export function openEmergencyStop(session,trigger){
 const {d,body,footer}=dialog('Emergency Stop','stop',trigger);
 const content=el('div','','release-content'),error=el('p','','vpn-form-error');error.setAttribute('role','alert');body.append(content,error);
 const close=action('Cancel','close',()=>d.close());footer.append(close);
 async function load(){
  try{
   const report=await request('/api/health/global');
   content.append(badge(report.GlobalStop?'Active':'Inactive',report.GlobalStop?'active':'current'),
    el('p','Pause configured protected operations. Existing in-flight operations may require reconciliation.','muted'));
   if(session.role!=='owner')return;
   const reason=el('textarea');reason.placeholder='Enter reason';reason.required=true;reason.maxLength=500;
   const rl=el('label','Reason');rl.append(reason);content.append(rl);
   const pw=el('input');pw.type='password';pw.autocomplete='current-password';pw.required=true;
   const pl=el('label','Owner password');pl.append(pw);content.append(el('strong','Owner verification required'),pl);
   const factor=el('input');factor.autocomplete='one-time-code';
   try{const profile=await request('/api/console/profile');if(profile.factor||profile.required){const fl=el('label','Authenticator or recovery code');fl.append(factor);content.append(fl)}}catch{}
   const change=action(report.GlobalStop?'Release stop':'Activate stop','revoke',async()=>{
    if(change.disabled||!reason.reportValidity()||!pw.reportValidity())return;
    change.disabled=true;try{
     await post('/api/security/reauthenticate',{password:pw.value,factor:factor.value},session);
     session.csrf=(await request('/api/console/session')).csrf;
     const verb=report.GlobalStop?'release':'stop';
     await post('/api/health/global/'+verb,{revision:report.StopRevision,confirm:verb.toUpperCase()+' global',reason:reason.value.trim()},session);
     d.close();trigger?.dispatchEvent(new Event('stop-refresh'));
    }catch{error.textContent='Action could not be confirmed. Check status before retrying.'}
    finally{pw.value='';factor.value='';change.disabled=false}
   },'danger');footer.append(change);
   d.addEventListener('close',()=>{pw.value='';factor.value=''},{once:true});
  }catch{content.replaceChildren(el('p','Global stop status could not be verified.','muted'))}
 }load();
}
export function openSystemInfo(trigger){
 const {d,body,footer}=dialog('System information','systemGroup',trigger);
 footer.append(action('Close','close',()=>d.close()));
 request('/api/console/build').then(v=>{
  const grid=el('div','','release-grid');
  for(const [label,value] of [['HCM Manager',v.version],['Go runtime',v.go],['SQLite',v.sqlite],['Shop schema',v.schema],
   ['Operating system',v.os],['Architecture',v.arch],['Installation',v.installation],['Admin Web',v.admin_web],
   ['Customer Mini App',v.mini_app],['Telegram Bot','Unavailable'],['Installer','Unavailable'],
   ['3x-UI / Xray versions','Unavailable']])grid.append(tile(label,value));
  body.replaceChildren(grid)
 }).catch(()=>body.append(el('p','System information unavailable.')));
}
