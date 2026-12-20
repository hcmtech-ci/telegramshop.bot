import {request} from './api.js';

import {CompactSettingsList} from './compact-settings-list.js';

import {element as el,stateCard} from './components.js';

import {button} from './buttons.js';
import {presentVerification} from './security-dialog.js';
import {AuditRecords} from './admin-overlays.js';
import {iconNode} from './icons.js';
import {imagePreview} from './image-preview.js';
import {profileCrop} from './profile-crop.js';

import {cardSurface,cardHeader,cardBody,cardMetadata,cardStatus,CompactRecord,CompactMetricGrid} from './compact-card.js';

import {PageToolbar,CompactUnderlineTabs} from './management-ui.js';



const when=n=>n?new Date(n*1000).toLocaleString():'Unavailable';

const btn=(label,fn,variant='outline')=>{const b=button(label,{variant});b.type='button';b.onclick=fn;return b};

const field=(name,label,type='text',value='')=>{const l=el('label',label),i=el('input');i.name=name;i.type=type;i.value=value??'';l.append(i);return [l,i]};

const card=(title,detail)=>{const c=cardSurface(el('section'),{kind:'record'});c.append(cardHeader(el('h2',title)));if(detail)c.append(cardBody(el('p',detail,'muted')));return c};

function modal(title){

 const d=el('dialog','','drawer vpn-drawer'),h=el('h2',title),body=el('div','','vpn-drawer-content');

 h.id='system-'+crypto.randomUUID();d.setAttribute('aria-labelledby',h.id);

 d.append(h,body,btn('Close',()=>d.close(),'secondary'));document.body.append(d);

 d.addEventListener('close',()=>d.remove(),{once:true});d.showModal();return {d,body};

}



export function mountSystem(root,page,session,head){

 let disposed=false,seq=0;

 const post=(url,body)=>request(url,{method:'POST',body,csrf:session.csrf,timeout:45000});

 const refresh=()=>load();

 const toolbar=PageToolbar(head,{onRefresh:refresh});

 const body=el('div','','system-workspace');root.append(body);

 async function verify(presentation=""){

  const {d,body}=modal('Verify your session');if(presentation==='template')d.classList.add('template-dialog');

  return new Promise(resolve=>{

   let ok=false;const form=el('form','','vpn-form'),[pl,p]=field('password','Password','password'),[fl,f]=field('factor','Authenticator or recovery code if enabled');

   p.required=true;p.autocomplete='current-password';f.autocomplete='one-time-code';

   const submit=button('Verify',{variant:'primary'});submit.type='submit';const error=el('p','','vpn-form-error');error.setAttribute('role','alert');

   form.append(pl,fl,submit,error);body.append(form);presentVerification(d,form,error,submit);

   d.addEventListener('close',()=>{p.value='';f.value='';resolve(ok)},{once:true});

   form.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;submit.disabled=true;

    try{await post('/api/security/reauthenticate',{password:p.value,factor:f.value});session.csrf=(await request('/api/console/session')).csrf;ok=true;d.close()}

    catch{error.textContent='Verification failed';p.value='';f.value=''}finally{submit.disabled=false}};

  });

 }

 function edit(title,fields,save,{sensitive=true,extra}={}){

  const {d,body}=modal(title),form=el('form','','vpn-form'),error=el('p','','vpn-form-error');error.setAttribute('role','alert');

  for(const f of fields)form.append(f);

  const submit=button('Save',{variant:'primary'});submit.type='submit';form.append(submit,error);body.append(form);

  if(extra)extra(body,form);

  form.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;submit.disabled=true;

   try{if(sensitive&&!await verify())return;await save(new FormData(form));d.close();await load()}

   catch(e){error.textContent=e.status===409?'Changed elsewhere. Refresh and retry.':'Unable to save. Check the values and permissions.'}

   finally{submit.disabled=false}};

 }

 function values(form){return Object.fromEntries([...form].filter(([,v])=>typeof v==='string'))}

 async function action(url,data,confirmText){

  const {d,body}=modal('Confirm action');body.append(el('p',confirmText));

  const b=btn('Confirm',async()=>{if(b.disabled)return;b.disabled=true;

   try{if(!await verify())return;const result=await post(url,data);if(result?.verified){b.remove();body.append(el('p','Archive verification passed.'));await load();return}d.close();await load()}catch{body.append(stateCard('Unavailable','Action could not be completed.'))}finally{b.disabled=false}},'primary');body.append(b);

 }

 function profileEditor(v){

  const [nl,n]=field('display_name','Display name','text',v.display_name);n.maxLength=80;

  const remove=el('input');remove.type='checkbox';const rl=el('label','','profile-picture-remove');rl.append(remove,document.createTextNode('Remove current picture'));
  const picker=profileCrop({current:v.has_avatar?'/api/console/profile/avatar?preview='+Date.now():'',remove});
  edit('Edit profile',[picker,nl],async form=>{
   const image=remove.checked?null:await picker.exportImage();
   const data=new FormData();data.set('display_name',n.value);data.set('avatar_mode',remove.checked?'remove':image?'replace':'keep');
   if(image)data.set('avatar_file',image,'profile.png');
   await post('/api/console/profile',data);
   window.dispatchEvent(new Event('console-profile-updated'));

  });

 }

 function passwordEditor(){

  const [pl,p]=field('password','New password','password'),[cl,c]=field('confirm','Confirm password','password');

  p.autocomplete=c.autocomplete='new-password';p.required=c.required=true;

  edit('Change password',[pl,cl],async()=>{await post('/api/console/password',{password:p.value,confirm:c.value});location.reload()});

 }

 function renderProfile(v){

  const c=card(v.display_name||v.username,v.username+' · '+v.role);

  if(v.has_avatar){const img=el('img');img.src='/api/console/profile/avatar';img.alt='Your profile picture';img.width=48;img.height=48;c.prepend(img)}

  c.append(btn('Edit profile',()=>profileEditor(v)),btn('Change password',passwordEditor));body.append(c);

 }

 function renderAdmins(v){

  const add=btn('Create admin',()=>{const [nl,n]=field('username','Username'),[pl,p]=field('password','Initial password','password');p.autocomplete='new-password';n.required=p.required=true;

   edit('Create admin',[nl,pl],async()=>post('/api/console/admins',{username:n.value,password:p.value}))},'primary');

  toolbar.actions.querySelectorAll(".admin-create-action").forEach(n=>n.remove());
  add.classList.add("admin-create-action");toolbar.actions.append(add);

  const grid=CompactMetricGrid({layout:'records',className:'admin-account-grid'}),avatars=new Map();

  for(const a of v.accounts){
   const c=cardSurface(el('article','','admin-account-card'),{kind:'record'}),head=el('div','','admin-account-head');
   const avatar=el('span',Array.from((a.username||'?').trim())[0]?.toUpperCase()||'?','admin-account-avatar');
   avatar.setAttribute('aria-hidden','true');avatars.set(a.username,avatar);
   const copy=el('div','','admin-account-copy'),name=el('strong',a.username,'admin-account-name');name.title=a.username;
   copy.append(name,el('span',a.role.charAt(0).toUpperCase()+a.role.slice(1)+' · '+(a.telegram_id?'Telegram linked · '+a.telegram_id:'Telegram unlinked'),'admin-account-meta'));
   head.append(avatar,copy,cardStatus(a.active?'Active':'Inactive',a.active?'success':'neutral'));c.append(head);
   const actions=el('div','','admin-account-actions');
 const accountAction=(label,fn,icon)=>{const b=btn(label,fn);b.dataset.actionIcon=icon;b.prepend(iconNode(icon));return b};

   if(a.role==='admin'){

    actions.append(accountAction('Edit',()=>{const [nl,n]=field('username','Username','text',a.username),[al,active]=field('active','Active','checkbox');active.checked=a.active;

     edit('Edit admin',[nl,al],async()=>post('/api/console/admins/'+a.id,{username:n.value,active:active.checked?'1':'0'}))},'edit'),

     accountAction('Permissions',()=>{const inputs=[],checks={};for(const p of v.permissions){const [l,i]=field(p,p,'checkbox');i.checked=a.permissions[p]===true;checks[p]=i;inputs.push(l)}

      edit('Admin permissions',inputs,async()=>{const data=new URLSearchParams({account:String(a.id)});for(const p of v.permissions)if(checks[p].checked)data.append('permission',p);await post('/api/owner/permissions',data)})},'shield'),

     accountAction('Telegram link',()=>{const [l,i]=field('telegram_id','Telegram ID (empty to unlink)','text',a.telegram_id||'');edit('Telegram link',[l],async()=>post('/api/owner/telegram',{account:String(a.id),telegram_id:i.value}))},'telegram'));

   if(actions.childElementCount)c.append(actions);
   }grid.append(c);

  }body.append(grid);
  request('/api/console/profile').then(p=>{
   const avatar=avatars.get(p.username);if(!p.has_avatar||!avatar?.isConnected)return;
   const img=el('img');img.alt='';img.onload=()=>{if(avatar.isConnected)avatar.replaceChildren(img)};img.src='/api/console/profile/avatar';
  }).catch(()=>{});

 }

 function renderSecurity(v){

  const c=card('Two-factor authentication',v.factor?'TOTP enabled':'TOTP disabled');

  if(!v.factor)c.append(btn('Enable TOTP',()=>factorFlow('enroll')));

  else {if(!v.required)c.append(btn('Disable TOTP',()=>factorFlow('disable')));c.append(btn('New recovery codes',()=>factorFlow('regenerate')))}

  c.append(btn('Sessions',sessions));

  if(session.permissions.owner){c.append(btn(v.require_admin_totp?'Allow optional Admin 2FA':'Require Admin 2FA',()=>action('/api/owner/policy',{required:v.require_admin_totp?'0':'1'},'Change the Admin 2FA policy?')))}

  body.append(c);

  const history=card('Security events');for(const e of v.events)history.append(cardMetadata([e.action,when(e.at)]));body.append(history);

 }

 async function factorFlow(mode){

  const {d,body}=modal('Two-factor authentication');

  const form=el('form','','vpn-form'),[pl,p]=field('password','Password','password'),[fl,f]=field('factor','Authenticator or recovery code');p.required=true;p.autocomplete='current-password';

  const err=el('p','','vpn-form-error');err.setAttribute('role','alert');const submit=button('Continue',{variant:'primary'});submit.type='submit';

  form.append(pl,fl,submit,err);body.append(form);

  form.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;submit.disabled=true;

   try{const result=await post('/api/security/'+mode,{password:p.value,factor:f.value});p.value=f.value='';

    if(mode==='enroll'){

     body.replaceChildren(el('p','Add this secret to your authenticator and enter its current code.'),el('code',result.secret));

     const confirm=el('form','','vpn-form'),[l,code]=field('factor','Authenticator code'),b=button('Confirm enrollment',{variant:'primary'});b.type='submit';confirm.append(l,b);body.append(confirm);

     confirm.onsubmit=async ev=>{ev.preventDefault();if(b.disabled)return;b.disabled=true;try{const r=await post('/api/security/confirm',{factor:code.value});showCodes(body,r.codes)}catch{b.disabled=false;body.append(el('p','Verification failed'))}};

    }else if(result?.codes)showCodes(body,result.codes);

    else {d.close();location.reload()}

   }catch{err.textContent='Verification failed'}finally{submit.disabled=false}};

  d.addEventListener('close',()=>location.reload(),{once:true});

 }

 function showCodes(body,codes){body.replaceChildren(el('p','Save these recovery codes securely. They are shown once.'),el('pre',(codes||[]).join('\n')))}

 async function sessions(){

  const {body}=modal('Sessions');try{const rows=await request('/api/sessions');for(const s of rows){const c=card(s.current?'Current session':'Other session',when(s.expires_at));if(!s.current)c.append(btn('Revoke',()=>action('/api/sessions/revoke',{session:s.reference},'Revoke this session?')));body.append(c)}}

  catch{body.append(stateCard('Unavailable','Sessions could not be loaded.'))}

 }

 function renderSettings(v){

  const c=card('General settings',v.timezone);

  c.append(btn('Edit settings',()=>{const [zl,z]=field('timezone','IANA timezone','text',v.timezone);

   edit('General settings',[zl],async()=>post('/api/console/system-settings',{timezone:z.value}))}));body.append(c);

  const links=card('System controls','Capacity and Emergency Stop remain protected by their existing management routes.');

  const audit=card('Configuration audit','Recent Owner configuration changes.');

  audit.append(btn('View audit',async()=>{const {body}=modal('Configuration audit');body.append(el('p','Loading…','muted'));
   try{const rows=await request('/api/console/system-audit');body.replaceChildren(rows.length?AuditRecords(['Event','Target','Actor','Time'],rows.map(e=>[e.action,e.target,'Actor '+e.actor_id,when(e.at)])):stateCard('No records','No configuration changes recorded.'))}
   catch{body.replaceChildren(stateCard('Unavailable','Audit could not be loaded.'))}}));body.append(audit);

  for(const [id,label] of [['panels','Panels and capacity'],['health','Server health and Emergency Stop'],['backup','Backup & Restore']]){const a=el('a',label);a.href='#'+id;links.append(a,el('br'))}body.append(links);

 }

 function renderTemplates(rows){
  const grid=CompactMetricGrid({layout:'records'});grid.classList.add('template-grid');
  for(const t of rows){
   const c=card(t.key,t.body);c.classList.add('template-card');
   c.append(btn('Edit',()=>openTemplate(t)));grid.append(c);
  }
  body.append(grid);
 }
 function openTemplate(t){
  const {d,body:content}=modal('Edit template');d.classList.add('template-dialog');
  const heading=d.querySelector(':scope > h2'),close=d.querySelector(':scope > button:last-child');
  const dismiss=button('Close dialog',{variant:'icon',icon:'×'});dismiss.onclick=()=>d.close();heading.append(dismiss);
  const footer=el('div','','template-footer');close.before(footer);footer.append(close);
  const form=el('form','','template-form'),label=el('label','Message'),message=el('textarea');
  form.id='template-form-'+crypto.randomUUID();message.value=t.body;message.rows=6;label.append(message);
  const required=el('p','Required: '+(t.fields.join(', ')||'None'),'muted');
  const error=el('p','','vpn-form-error');error.setAttribute('role','alert');
  form.append(label,required,error);content.append(form);
  const preview=btn('Preview',async()=>{
   if(preview.disabled)return;preview.disabled=true;
   const view=modal('Template preview');view.d.classList.add('template-dialog');
   const vh=view.d.querySelector(':scope > h2'),vc= view.d.querySelector(':scope > button:last-child');
   const x=button('Close dialog',{variant:'icon',icon:'×'});x.onclick=()=>view.d.close();vh.append(x);
   const vf=el('div','','template-footer');vc.before(vf);vf.append(vc);
   view.body.append(el('p','Loading…','muted'));
   try{const result=await post('/api/console/templates/preview',{key:t.key,body:message.value});
    if(view.d.open)view.body.replaceChildren(el('div',result.preview??'','template-preview-text'));
   }catch{if(view.d.open)view.body.replaceChildren(el('p','Invalid placeholders','vpn-form-error'))}
   finally{preview.disabled=false}
  });
  const save=button('Save',{variant:'primary'});save.type='submit';save.setAttribute('form',form.id);
  footer.append(preview,save);
  form.onsubmit=async e=>{
   e.preventDefault();if(save.disabled)return;save.disabled=true;preview.disabled=true;error.textContent='';
   try{if(!await verify('template'))return;
    await post('/api/console/templates',{key:t.key,body:message.value,revision:String(t.revision)});
    d.close();await load();
   }catch(err){error.textContent=err.status===409?'Changed elsewhere. Refresh and retry.':'Unable to save. Check the values and permissions.'}
   finally{save.disabled=false;preview.disabled=false}
  };
 }
 async function support(){
  const rows=await request('/api/console/support'),grid=CompactMetricGrid({layout:'records'});
  grid.classList.add('support-inbox-grid');
  for(const r of rows){
   const c=cardSurface(el('article','','support-inbox-card')),avatar=el('span',String(r.name||r.customer_id||'?').trim().slice(0,1).toUpperCase(),'support-avatar');
   avatar.setAttribute('aria-hidden','true');
   const identity=el('div','','support-identity');
   identity.append(el('strong',r.name||String(r.customer_id)),el('span','Customer ID · '+r.customer_id,'muted'));
   const open=btn('Open conversation',async()=>{
    const {d,body}=modal('Support conversation');d.classList.add('support-conversation-dialog');
    const footer=el('div','','support-conversation-footer'),close=d.querySelector(':scope > button:last-child');
    close.before(footer);footer.append(close);
    body.append(el('strong',r.name||String(r.customer_id),'support-conversation-name'));
    const messagesArea=el('div','','support-messages');body.append(messagesArea);
    messagesArea.append(el('p','Loading…','muted'));
    try{
     const messages=await request('/api/console/support/'+r.customer_id);
     if(!d.open)return;
     messagesArea.replaceChildren();
     if(!messages.length)messagesArea.append(el('p','No messages recorded.','muted'));
     for(const m of messages){
      const item=el('article','','support-message');
      item.dataset.direction=m.direction||'';
      item.append(el('strong',String(m.direction||'Message')+' · '+String(m.delivery||'Unavailable')),
       el('p',m.body||'','support-message-body'));
      if(m.attachment){const img=el('img','','support-message-attachment');img.alt='Customer attachment';img.src='/api/console/support/'+r.customer_id+'/messages/'+m.id+'/image';item.append(img)}
      const meta=el('div','','support-message-meta');
      for(const v of [m.at,m.kind,m.actor,m.role])if(v!=null&&v!=='')meta.append(el('span',String(v)));
      item.append(meta);messagesArea.append(item);
     }
     const read=btn('Mark read',async()=>{
      if(read.disabled)return;read.disabled=true;
      try{await post('/api/console/support/'+r.customer_id+'/read',{});await load()}
      catch{error.textContent='Unable to mark read. Please retry.';read.disabled=false}
     });
     const form=el('form','','support-reply-form'),label=el('label','Reply (text only)'),text=el('textarea');
     form.id='support-reply-'+crypto.randomUUID();text.maxLength=4000;text.required=true;label.append(text);
     const submit=button('Review reply',{variant:'primary'});submit.type='submit';submit.setAttribute('form',form.id);
     const error=el('p','','vpn-form-error');error.setAttribute('role','alert');
     form.append(label,error);body.append(form);footer.prepend(read);footer.append(submit);
     const requestID=crypto.randomUUID();let attempted=false;
     form.onsubmit=async ev=>{ev.preventDefault();if(submit.disabled||attempted||!text.value.trim())return;
      const review=modal('Confirm support reply');review.body.append(el('p',text.value,'support-message-body'));
      const confirm=btn('Send reply',async()=>{if(confirm.disabled)return;confirm.disabled=true;
       try{if(!await verify()){confirm.disabled=false;return}
        attempted=true;submit.disabled=true;text.readOnly=true;
        const result=await post('/api/console/support/'+r.customer_id+'/reply',{body:text.value,request_id:requestID});
        review.d.close();error.textContent=result.delivery==='sent'?'Reply sent. Reopen the conversation to view history.':'Delivery unconfirmed. Check history before sending again.';
        await load();
       }catch{review.d.close();error.textContent='Delivery could not be confirmed. Check conversation history before sending again.'}
      },'primary');review.body.append(confirm);
     };
    }catch{messagesArea.replaceChildren(stateCard('Unavailable','Conversation could not be loaded.'))}
   });
   const header=el('div','','support-inbox-heading');header.append(avatar,identity);
   const actions=el('div','','support-inbox-actions');
   if(r.unread)actions.append(cardStatus('Unread','warning'));
   actions.append(open);c.append(header,actions);grid.append(c);
  }
  body.append(grid);
 }
 function compactSettings(){

  const cards=[...body.querySelectorAll('.hc-card')];

  if(!cards.length)return;

  const labels={profile:'Account',admins:'Admin accounts',security:'Security',settings:'System settings',telegram:'Bot configuration',support:'Conversations',templates:'Message templates',backup:'Backup management'};

  const icons={profile:'profile',admins:'admins',security:'security',settings:'settings',telegram:'telegram',support:'support',templates:'templates',backup:'backup'};

  const rowIcon=(title,fallback)=>{

   const t=title.toLowerCase();

   if(t.includes('emergency')||t.includes('security')||t.includes('authentication'))return 'shield';

   if(t.includes('backup')||t.includes('restore')||t.includes('snapshot'))return 'backup';

   if(t.includes('panel')||t.includes('capacity'))return 'panels';

   if(t.includes('telegram')||t.includes('bot'))return 'telegram';

   if(t.includes('general')||t.includes('time'))return 'clock';

   if(t.includes('template')||page==='templates')return 'templates';

   if(t.includes('support')||page==='support')return 'support';

   return fallback;

  };

  const grouped=new Map(),extras=[...body.children].filter(n=>n.tagName==='BUTTON');

  for(const c of cards){

   const title=c.querySelector('h2')?.textContent||'Details';

   const description=c.querySelector('.hc-card-body')?.textContent?.trim()||c.querySelector('.hc-card-meta')?.textContent?.trim()||'';

   const name=page==='security'&&title==='Security events'?'Activity':page==='settings'&&title==='System controls'?'Infrastructure':labels[page];

   if(!grouped.has(name))grouped.set(name,[]);

   const actions=[...c.querySelectorAll('button,a')];

   if((page==='profile'||page==='security')&&actions.length){

    for(const action of actions){

     const label=action.textContent.trim();

     const icon=/password|recovery/i.test(label)?'key':/session/i.test(label)?'clock':/profile/i.test(label)?'image':'shield';

     grouped.get(name).push({label,value:label==='Edit profile'?description:'',icon,open:()=>action.click()});

    }

    continue;

   }

   if(page==='settings'&&title==='System controls'&&actions.length){

    for(const link of actions)grouped.get(name).push({label:link.textContent,icon:rowIcon(link.textContent,'panels'),open:()=>link.click()});

    continue;

   }

   grouped.get(name).push({label:title,value:description.length>96?description.slice(0,93)+'…':description,icon:rowIcon(title,icons[page]),open:()=>{

    if(actions.length===1){actions[0].click();return}

    const detail=modal(title);detail.body.append(c);

    for(const action of actions)action.addEventListener('click',()=>detail.d.close(),{once:true,capture:true});

   }});

  }

  if(page==='admins'){
   for(const old of toolbar.actions.querySelectorAll('.admin-create-action'))old.remove();
   for(const extra of extras){extra.classList.add('admin-create-action');toolbar.actions.append(extra)}
  }
  body.replaceChildren(...(page==='admins'?[]:extras),CompactSettingsList([...grouped].map(([title,items])=>({title,items}))));

 }

 async function load(){

  const ticket=++seq;body.replaceChildren(el('p','Loading…','muted'));toolbar.freshness?.update('loading');

  try{

   if(page==='support'){body.replaceChildren();await support()}

   else if(page==='backup'){

    const v=await request('/api/console/backups');if(ticket!==seq||disposed)return;

    body.replaceChildren(card('Protected restore','Verify the encrypted archive here first. A privileged local Linux operator must stop Shop services, preserve the current database pair and recovery key securely, and follow the offline recovery guide. Restore requires explicit confirmation and can replace newer financial records. Browser restore is unavailable.'));

    body.append(card('Offline restore steps','Use shop-go restore-start with absolute paths for the data directory, intended encrypted archive and a new pre-restore archive. Keep the recovery key outside the browser. After interruption, use shop-go restore-status and shop-go restore-recover before restarting services.'));
    if(!v.available)body.append(stateCard('Unavailable','The server backup directory is not configured or accessible.'));

    else {const grid=CompactMetricGrid({layout:'records'});for(const r of v.records){

     const c=card(r.kind+' backup',when(r.modified));c.append(cardMetadata([Math.ceil(r.size/1024)+' KB',r.reference.slice(0,12)]));

     c.append(btn('Verify archive',()=>action('/api/console/backups/verify',{reference:r.reference},'Verify this encrypted archive?')));grid.append(c)

    }body.append(grid);if(!v.records.length)body.append(stateCard('No backups','No recognized archives were found.'))}

    body.append(card('Existing backup policy','15-minute snapshots: latest 3 retained. Daily snapshots: 06:30 Asia/Yangon, 7 retained. Schedule shown is the existing scheduler policy.'))

    const delivery=v.delivery;

    body.append(card('Telegram delivery',delivery?.state==='recorded'

      ? 'Last recorded interval: '+when(delivery.last_recorded?.interval)+' · Daily: '+when(delivery.last_recorded?.daily)+'. Live delivery status is unverified.'

      : 'Delivery records unavailable. Live delivery status is unverified.'));

   }

   else if(page==='telegram'){
    const v=await request('/api/console/bot-settings');if(ticket!==seq||disposed)return;
    const c=card('Telegram Bot', (v.configured?'Credential configured':'No credential configured')+' · '+(v.enabled?'Enabled':'Disabled')+(v.restart_required?' · Restart required':''));
    c.append(btn('Edit bot settings',()=>{
     const [tl,t]=field('token','New bot token (leave blank to keep current)','password');
     t.autocomplete='new-password';t.spellcheck=false;
     const [il,i]=field('reminder_minutes','Reminder interval (minutes)','number',v.reminder_minutes);
     i.min=1;i.max=1440;i.required=true;
     const [ql,q]=field('low_quota_percent','Low quota warning (%)','number',v.low_quota_percent);
     q.min=1;q.max=50;q.required=true;
     edit('Telegram Bot settings',[tl,il,ql,el('p','New credentials are validated before saving. Restart the service to activate changes.','muted')],async()=>{
      try{await post('/api/console/bot-settings',{token:t.value,reminder_minutes:i.value,low_quota_percent:q.value,revision:String(v.revision)})}
      finally{t.value=''}
     });
    }));
    body.replaceChildren(c);
   }

   else{

    const endpoint={profile:'profile',admins:'admins',security:'security',settings:'system-settings',templates:'templates'}[page];

    const v=await request('/api/console/'+endpoint);if(ticket!==seq||disposed)return;body.replaceChildren();

    ({profile:renderProfile,admins:renderAdmins,security:renderSecurity,settings:renderSettings,templates:renderTemplates})[page]?.(v);

   }

   if(!["admins","support"].includes(page))compactSettings();

   toolbar.freshness?.update('fresh');

  }catch{if(!disposed&&ticket===seq){body.replaceChildren(stateCard('Unavailable','Unable to load this workspace.'));toolbar.freshness?.update('unavailable')}}

 }

 load();return ()=>{disposed=true;seq++;toolbar.dispose?.()};

}
