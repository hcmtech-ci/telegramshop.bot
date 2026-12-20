import {request} from './api.js';
import {element as el,stateCard,confirmDialog} from './components.js';
import {CompactRecord,CompactFacts,cardStatus} from './compact-card.js';
import {PageToolbar} from './management-ui.js';
import {visibleModules} from './modules.js';

// Read-only projections of existing authorized endpoints. Server guards remain authoritative.
export function mountObservedWorkspace(root,page,session,head){
 let disposed=false,controller=null;
 const body=el('div','','observed-grid');root.append(body);
 const toolbar=PageToolbar(head,{onRefresh:load});
 const get=path=>request(path,{signal:controller.signal});
 const link=(title,route)=>{const a=el('a',title,'observed-link');a.href='#'+route;return a};
 function details(title,content){
  const d=el('dialog','','drawer vpn-drawer'),h=el('h2',title),close=el('button','Close');
  h.id='observed-'+crypto.randomUUID();d.setAttribute('aria-labelledby',h.id);close.onclick=()=>d.close();
  d.append(h,content,close);document.body.append(d);d.addEventListener('close',()=>d.remove(),{once:true});d.showModal();return d;
 }
 function record(title,status,facts,open){return CompactRecord({title,status:status?cardStatus(status):null,facts,open})}
 async function protectedAction(button,title,description,path,body,done){
  if(button.disabled)return;button.disabled=true;
  try{
   if(!await confirmDialog(title,description))return;
   const {verify}=await import('./operations.js');
   if(!await verify(session))return;
   await request(path,{method:'POST',body,csrf:session.csrf,timeout:45000});
   done();
  }catch{
   const message=el('p','Review unavailable or changed. Refresh before retrying.','muted');
   message.setAttribute('role','alert');button.after(message);
  }finally{button.disabled=false}
 }
 function syncSettings(settings,panel=null){
  const form=el('form','','vpn-form'),fields={},enabled=el('select');
  for(const [value,text] of [['1','Enabled'],['0','Disabled']]){const o=el('option',text);o.value=value;enabled.append(o)}
  enabled.value=settings.automatic_enabled?'1':'0';fields.automatic_enabled=enabled;
  const label=el('label','Automatic synchronization');label.append(enabled);form.append(label);
  const specs=[['interval_seconds','Interval (seconds)',60,86400],['timeout_seconds','Timeout (seconds)',2,30],
   ['retry_limit','Retry limit',0,8],['retry_cooldown_seconds','Retry cooldown (seconds)',15,3600]];
  if(panel===null)specs.push(['max_concurrency','Maximum concurrency',1,2]);
  for(const [key,text,min,max] of specs){
   const l=el('label',text),input=el('input');input.type='number';input.min=String(min);input.max=String(max);
   input.required=true;input.value=String(settings[key]??'');fields[key]=input;l.append(input);form.append(l);
  }
  const save=el('button','Review settings');save.type='submit';form.append(save);
  const d=details(panel===null?'Global synchronization settings':'Panel synchronization settings',form);
  form.onsubmit=async e=>{
   e.preventDefault();if(save.disabled||!form.reportValidity())return;
   const body=Object.fromEntries(Object.entries(fields).map(([key,input])=>[key,input.value]));
   await protectedAction(save,'Confirm synchronization settings','Apply the displayed synchronization schedule?',
    panel===null?'/api/sync/settings':'/api/panels/'+panel+'/sync-settings',body,()=>{d.close();load()});
  };
 }
 function transferPreview(){
  const form=el('form','','vpn-form'),kind=el('select'),id=el('input'),result=el('div','','stack');
  for(const value of ['order','free']){const option=el('option',value);option.value=value;kind.append(option)}
  id.type='number';id.min='1';id.step='1';id.required=true;
  for(const [text,input] of [['Key kind',kind],['Key ID',id]]){const label=el('label',text);label.append(input);form.append(label)}
  const submit=el('button','Preview');submit.type='submit';form.append(submit,result);
  const d=details('Read-only transfer preview',form);
  form.onsubmit=async e=>{
   e.preventDefault();if(submit.disabled||!form.reportValidity())return;submit.disabled=true;result.replaceChildren(el('p','Loading…'));
   const selectedKind=kind.value,selectedId=id.value;
   try{
    const v=await get('/api/transfers/preview?'+new URLSearchParams({key_kind:selectedKind,key_id:selectedId}));
    if(!d.open)return;
    result.replaceChildren(CompactFacts([v.customer_name||'Customer name unavailable','Source · '+v.source_panel_name,'Group · '+v.source_group_name,'Observed · '+v.source_observed_at,'Devices · '+v.device_limit]),el('p','Execution disabled. Preview does not change keys or capacity.'));
    for(const reason of v.blocking_reasons||[])result.append(el('p',reason));
    for(const target of v.destinations||[]){
     const candidate=record(target.panel_name+' · '+target.inbound_id,target.availability,[
      target.group_name,target.compatibility,...(target.warnings||[]),...(target.blocking_reasons||[])
     ]);
     if(target.recommended&&target.availability==='available'&&!target.blocking_reasons?.length&&v.preview_revision&&!v.blocking_reasons?.length){
      const create=el('button','Create review'),idempotency=crypto.randomUUID();create.type='button';
      create.onclick=async()=>{
       if(create.disabled)return;create.disabled=true;
       try{
        // A destination-scoped preview has its own revision. Recheck it before confirmation.
        const scoped=await get('/api/transfers/preview?'+new URLSearchParams({key_kind:selectedKind,key_id:selectedId,destination_panel_id:target.panel_id,destination_inbound_id:target.inbound_id}));
        const current=scoped.destinations?.find(x=>x.panel_id===target.panel_id&&x.inbound_id===target.inbound_id);
        if(!d.open||!current?.recommended||current.availability!=='available'||current.blocking_reasons?.length||scoped.blocking_reasons?.length||!scoped.preview_revision)throw Error();
        create.disabled=false;
        await protectedAction(create,'Create transfer review','Create a local review record only. No client or capacity will change.',
         '/api/transfers/reviews',{key_kind:selectedKind,key_id:selectedId,destination_panel_id:target.panel_id,
          destination_inbound_id:target.inbound_id,preview_revision:scoped.preview_revision,idempotency_key:idempotency,confirm:'CREATE REVIEW'},
         ()=>{d.close();load()});
       }catch{create.after(el('p','Preview changed or unavailable. Refresh before retrying.','muted'))}
       finally{create.disabled=false}
      };
      candidate.append(create);
     }
     result.append(candidate);
    }
   }catch{result.replaceChildren(stateCard('Unavailable','The current key or destination evidence could not be verified.'))}
   finally{submit.disabled=false}
  };
 }
 async function load(){
  controller?.abort();controller=new AbortController();const signal=controller.signal;
  toolbar.freshness.update('loading');body.replaceChildren(el('p','Loading…','muted'));
  try{
   const nodes=[];
   if(page==='health'){
    const [global,panels]=await Promise.all([get('/api/health/global'),get('/api/health')]);
    nodes.push(record('Emergency Stop',typeof global.GlobalStop==='boolean'?(global.GlobalStop?'Active':'Inactive'):'Unknown',[]));
    for(const p of panels||[]){
     const host=p.Fresh?p.Latest?.Host:null;
     nodes.push(record('Panel #'+p.Panel,p.Fresh?(p.Latest?.State||'Unknown'):'Stale / unknown',[
      'Mode · '+(p.Mode||'Unknown'),host?.cpu_percent!=null?'CPU · '+host.cpu_percent+'%':'CPU unavailable',
      host?.memory?.total>0?'RAM · '+Math.round(host.memory.used/host.memory.total*100)+'%':'RAM unavailable'
     ],()=>{const box=el('div','','stack');box.append(CompactFacts(['Mode · '+p.Mode,'Global stop · '+String(p.GlobalStop),'Panel stop · '+String(p.PanelStop)]),link('Manage panel','panels'));details('Panel #'+p.Panel,box)}));
    }
    if(panels?.length===50)nodes.push(stateCard('More panels','Open Panels to inspect individual panels. This summary shows the first 50.'));
    nodes.push(link('Manage panels and Emergency Stop','panels'));
   }else if(page==='sync'){
    const [settings,panels,conflicts]=await Promise.all([get('/api/sync/settings'),get('/api/panels'),get('/api/sync/conflicts')]);
    nodes.push(record('Global synchronization',settings.automatic_enabled==null?'Unknown':settings.automatic_enabled?'Enabled':'Disabled',['Panel synchronization settings'],
     ()=>syncSettings(settings)));
    for(const p of panels||[]){
     const s=await get('/api/panels/'+p.id+'/sync-status').catch(()=>null);
     nodes.push(record(p.name,s?.evidence?.fresh?'Fresh':'Unavailable or stale',[
      'Clients · '+(s?.evidence?.client_count??'Unavailable'),'Open conflicts · '+(s?.open_conflict_count??'Unavailable')
     ],async()=>{
      const box=el('div','','stack'),d=details(p.name+' · Sync history',box);box.append(el('p','Loading…'));
      try{const history=await get('/api/panels/'+p.id+'/sync-history');if(!d.open)return;box.replaceChildren();
       for(const e of history.history||[])box.append(record(e.status,null,[e.started_at,e.trigger,'Conflicts · '+e.conflict_count]));
       if(!box.childNodes.length)box.append(stateCard('No records','No synchronization history recorded.'));
       const configure=el('button','Edit synchronization settings');configure.type='button';
       configure.onclick=async()=>{try{const config=await get('/api/panels/'+p.id+'/sync-settings');if(d.open)syncSettings(config,p.id)}
        catch{configure.after(el('p','Settings unavailable.'))}};
       box.append(configure,link('Manage panel','panels'));
      }catch{box.replaceChildren(stateCard('Unavailable','Sync history could not be loaded.'))}
     }));
    }
    nodes.push(record('Recorded conflicts',null,['Count · '+(Array.isArray(conflicts?.conflicts)?conflicts.conflicts.length:'Unavailable')],()=>{
     const box=el('div','','stack'),d=details('Synchronization conflicts',box);
     for(const c of conflicts?.conflicts||[]){
      const row=record(c.kind,c.state,['Panel · '+c.panel_id,'Inbound · '+c.inbound_id,'Severity · '+c.severity,'Last seen · '+c.last_seen]);
      if(c.state==='open'){
       const ack=el('button','Acknowledge');ack.type='button';
       ack.onclick=()=>protectedAction(ack,'Acknowledge conflict','Record acknowledgment without changing remote clients.',
        '/api/sync/conflicts/'+c.id+'/acknowledge',{},()=>{d.close();load()});row.append(ack);
      }
      box.append(row);
     }
     if(!box.childNodes.length)box.append(stateCard('No records','No synchronization conflicts recorded.'));
    }));
   }else if(page==='transfers'){
    const [cap,reviews]=await Promise.all([get('/api/transfers/capabilities'),get('/api/transfers/reviews')]);
    nodes.push(record('Transfer execution',cap.execution_enabled?'Unexpected capability':'Disabled',['Remote execution is unavailable. Reviews record local decisions and evidence only.']));
    const preview=el('button','Preview transfer');preview.onclick=transferPreview;nodes.push(preview);
    for(const r of reviews||[])nodes.push(record('Key '+r.key_kind+' #'+r.key_id,r.status,[
     'Source panel · '+r.source_panel_id,'Destination panel · '+r.destination_panel_id,'Updated · '+r.updated_at
    ],async()=>{
     const box=el('div','','stack'),d=details('Transfer review',box);box.append(el('p','Loading…'));
     try{const v=await get('/api/transfers/reviews/'+encodeURIComponent(r.review_id));if(!d.open)return;
      box.replaceChildren(CompactFacts(['Status · '+v.review.status,'Source inbound · '+v.review.source_inbound_id,'Destination inbound · '+v.review.destination_inbound_id]));
      for(const event of v.events||[])box.append(record(event.action,null,[event.actor_username,event.created_at,event.new_status]));
      if(v.review.status!=='rejected'){
       const choice=el('select');choice.setAttribute('aria-label','Review decision');
       for(const value of ['reviewed','deferred','rejected']){const option=el('option',value);option.value=value;choice.append(option)}
       const save=el('button','Save review decision');save.type='button';
       save.onclick=()=>protectedAction(save,'Confirm review decision','Record '+choice.value+' for this review. Remote execution remains disabled.',
        '/api/transfers/reviews/'+encodeURIComponent(r.review_id)+'/decision',
        {expected_status:v.review.status,expected_revision:v.review.revision,decision:choice.value,confirm:'REVIEW'},()=>{d.close();load()});
       box.append(choice,save);
      }
      const reconcile=el('button','Refresh reconciliation evidence');reconcile.type='button';
      reconcile.onclick=()=>protectedAction(reconcile,'Read remote evidence','Record current read-only evidence. No clients or financial records will change.',
       '/api/transfers/reviews/'+encodeURIComponent(r.review_id)+'/reconcile',{confirm:'RECONCILE READ ONLY'},()=>{d.close();load()});
      box.append(reconcile);
     }catch{box.replaceChildren(stateCard('Unavailable','Review history could not be loaded.'))}
    }));
    if(!reviews?.length)nodes.push(stateCard('No reviews','No transfer reviews have been recorded.'));
   }else{
    nodes.push(stateCard('Feature availability','Links reflect your account permissions. Module switching is unavailable here; security and financial protections remain mandatory.'));
    for(const [id,label] of visibleModules(session.permissions))nodes.push(record(label,null,[],()=>{location.hash=id}));
   }
   if(signal.aborted||disposed)return;body.replaceChildren(...nodes);toolbar.freshness.update('fresh');
  }catch{if(!signal.aborted&&!disposed){body.replaceChildren(stateCard('Unavailable','This workspace could not be loaded.'));toolbar.freshness.update('unavailable')}}
 }
 load();return ()=>{disposed=true;controller?.abort();toolbar.dispose()};
}
