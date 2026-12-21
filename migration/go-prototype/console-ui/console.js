import {cardSurface,cardHeader,cardMetadata} from './compact-card.js';
import {request} from './api.js';
import {visibleGroups,visibleModules} from './modules.js';
import {confirmDialog,element as el,stateCard} from './components.js';
import {profiles,validProfile} from './profiles.js';
import {accentFor} from './tokens.js';
import {setupAppearance} from './appearance.js';
import {setupSelectionColors} from './selection-colors.js';
import {setupDialogActions} from './dialog-actions.js';
import {setupOverlayPresentation} from './admin-overlays.js';
import {button,bindAction} from './buttons.js';
import {iconNode,featureIcons,groupIcons,setupActionIcons} from './icons.js';
import {signInForm} from './signin.js';
import {setupFloatingInputs} from './floating-inputs.js';
import {setupSemanticActions} from './semantic-actions.js';
import {openReleaseCenter,openEmergencyStop} from './release-center.js';
const $=id=>document.getElementById(id),main=$('content'),nav=$('sidebar');
async function updateHeaderAvatar(){
 const current=session;if(!current)return;
 try{
  const profile=await request('/api/console/profile');if(session!==current)return;
  const avatar=$('profile').querySelector('.profile-avatar');
  const initial=Array.from((profile.display_name||profile.username||'A').trim())[0]?.toUpperCase()||'A';
  avatar.textContent=initial;
  if(profile.has_avatar){const img=el('img');img.alt='';img.src='/api/console/profile/avatar?preview='+Date.now();img.onload=()=>{if(session===current&&avatar.isConnected)avatar.replaceChildren(img)}}
 }catch{}
}
window.addEventListener('console-profile-updated',updateHeaderAvatar);
const mobile=matchMedia('(max-width:720px)');
let session=null, generation=0, sessionCheck=0, opener=null,disposeDashboard=null;
let releaseTimer=null,releaseSession=null;
function stopReleaseChecks(){clearInterval(releaseTimer);releaseTimer=null;releaseSession=null}
function startReleaseChecks(current,button){
 if(releaseSession===current)return;
 stopReleaseChecks();releaseSession=current;
 if(current.role!=='owner')return;
 const check=async()=>{try{
  const v=await request('/api/console/releases',{timeout:20000});
  if(session!==current||!button.isConnected)return;
  button.querySelector('.version-dot')?.remove();
  if(v.state==='available'&&v.notify_owner!==false){const dot=el('span','','version-dot');dot.title='Update available';button.append(dot)}
 }catch{}};
 check();releaseTimer=setInterval(check,15*60*1000);
}
function pref(key,fallback){try{return JSON.parse(localStorage.getItem(key))??fallback}catch{return fallback}}
function save(key,value){try{localStorage.setItem(key,JSON.stringify(value))}catch{}}
function theme(value){document.documentElement.dataset.theme=value;$('theme').value=value}
const initial=pref('console-theme','system');theme(['system','light','dark'].includes(initial)?initial:'system');
$('theme').onchange=()=>{theme($('theme').value);save('console-theme',$('theme').value)};
function density(value){const valid=['compact','comfortable','spacious'];document.documentElement.dataset.density=valid.includes(value)?value:'compact';$('density').value=document.documentElement.dataset.density}
const legacyDensity=pref('console-density','auto');density(pref('console-density-v2',({auto:'compact',compact:'compact',standard:'comfortable',comfortable:'spacious'})[legacyDensity]||'compact'));$('density').onchange=()=>{density($('density').value);save('console-density-v2',$('density').value)};
setupAppearance();
setupSelectionColors();
setupDialogActions();
setupOverlayPresentation();
setupFloatingInputs();
setupActionIcons();
setupSemanticActions();
// Reuse the existing geometric navigation mark until branding supplies a logo.
$('brand-mark').append(iconNode('panels'));
$('menu').replaceChildren(iconNode('menu'));
$('notice').replaceChildren(iconNode('notifications'));

$('menu').dataset.variant='icon';$('appearance-open').dataset.variant='outline';$('signout').dataset.variant='ghost';
for(const b of document.querySelectorAll('dialog form button'))b.dataset.variant=b.value==='confirm'?'primary':'secondary';
document.body.classList.toggle('compact',pref('console-compact',false)===true);
const shade=el('button','','shade');shade.id='shade';shade.setAttribute('aria-label','Close navigation');document.body.append(shade);
function closeMobile(){nav.classList.remove('open');shade.classList.remove('open');$('menu').setAttribute('aria-expanded',String(!mobile.matches&&!document.body.classList.contains('compact')));if(opener){opener.focus();opener=null}}
function toggle(){
 if(mobile.matches){if(nav.classList.contains('open'))return closeMobile();opener=$('menu');nav.classList.add('open');shade.classList.add('open');$('menu').setAttribute('aria-expanded','true');nav.querySelector('a')?.focus()}
 else{const compact=document.body.classList.toggle('compact');save('console-compact',compact);$('menu').setAttribute('aria-expanded',String(!compact));
  const expanded=pref('console-groups',{});for(const group of nav.querySelectorAll('details'))group.open=compact||group.querySelector('[aria-current=page]')!==null||expanded[group.querySelector('summary').textContent]===true;
 }
}
$('menu').onclick=toggle;shade.onclick=closeMobile;
mobile.addEventListener('change',closeMobile);
document.addEventListener('keydown',e=>{
 if(e.key==='Escape'&&nav.classList.contains('open'))closeMobile();
 if(e.key==='Tab'&&mobile.matches&&nav.classList.contains('open')){
  const nodes=[...nav.querySelectorAll('a,summary,button')].filter(n=>n.getClientRects().length);
  if(!nodes.length)return;
  if(e.shiftKey&&document.activeElement===nodes[0]){e.preventDefault();nodes.at(-1).focus()}
  else if(!e.shiftKey&&document.activeElement===nodes.at(-1)){e.preventDefault();nodes[0].focus()}
 }
});
function toast(message){$('toast').textContent=message;$('toast').className='card';setTimeout(()=>{$('toast').textContent='';$('toast').className=''},3500)}
function closeProtectedDialogs(){
 for(const dialog of document.querySelectorAll('dialog[open]'))dialog.close('cancel');
}
function login(){
 sessionCheck++;
 closeProtectedDialogs();
 disposeDashboard?.();disposeDashboard=null;
 if($('stop-status')){$('stop-status').hidden=true;$('stop-status').removeAttribute('data-state')}$('role').textContent='';$('profile').open=false;
 const version=document.getElementById('build-version');if(version){version.hidden=true;version.replaceChildren()}
 stopReleaseChecks();session=null;generation++;import('./operations.js').then(m=>m.clearOperationReadState());nav.replaceChildren();$('profile').hidden=true;$('notice').hidden=true;$('crumb').textContent='';
 document.body.classList.remove('auth-pending','auth-workspace');document.body.classList.add('auth-signin');
 main.replaceChildren(signInForm(async form=>{
  await request('/login',{method:'POST',body:new FormData(form)});
  await start();
 }));
}
bindAction($('signout'),async()=>{await request('/logout',{method:'POST',body:{},csrf:session.csrf});$('profile').open=false;login()},{onError:()=>toast('Sign out failed')});
function render(){
 if(!session)return login();
 document.body.classList.remove('auth-pending','auth-signin');document.body.classList.add('auth-workspace');
 disposeDashboard?.();disposeDashboard=null;
 const allowed=visibleModules(session.permissions),route=location.hash.slice(1)||'overview',panelRoute=/^panel\/([1-9]\d{0,14})(?:\/(inbounds|clients|traffic|settings)(?:\/([1-9]\d{0,14}))?)?$/.exec(route),id=panelRoute?'panels':route;
 const selected=allowed.find(([key])=>key===id);
 main.dataset.accent=accentFor(id);
 nav.replaceChildren();
 const expanded=pref('console-groups',{});
 for(const [group,items] of visibleGroups(session.permissions)){
  const parent=group?el('details'):nav;
  if(group){parent.open=document.body.classList.contains('compact') || items.some(([key])=>key===id) || expanded[group]===true;const summary=el('summary',group);if(groupIcons[group])summary.prepend(iconNode(groupIcons[group]));parent.append(summary);nav.append(parent);
   parent.ontoggle=()=>{if(document.body.classList.contains('compact'))return;const prefs=pref('console-groups',{});prefs[group]=parent.open;save('console-groups',prefs)};
  }
  for(const [key,label,,icon] of items){
   const a=el('a'),mark=el('span','','icon');a.dataset.accent=accentFor(key);mark.setAttribute('aria-hidden','true');mark.append(iconNode(featureIcons[key]));
   a.append(mark,el('span',label,'label'));a.href='#'+key;a.title=label;a.setAttribute('aria-label',label);
   if(key===id)a.setAttribute('aria-current','page');parent.append(a);
  }
 }
 closeMobile();$('profile').hidden=false;$('role').textContent=session.role;
 let version=document.getElementById('build-version');
 if(!version){version=el('button','','header-version');version.id='build-version';version.type='button';$('notice').before(version)}
 version.hidden=false;version.onclick=()=>openReleaseCenter(session,version);
 const versionSession=session;
 request('/api/console/build').then(v=>{if(session===versionSession){if(typeof v?.version!=='string'||!/^v[0-9]+\.[0-9]+\.[0-9]+_hcm$/.test(v.version))throw Error('Version unavailable');const label=version.querySelector('span:not(.version-dot)')||el('span');label.textContent=v.version;if(!label.isConnected)version.prepend(label);version.setAttribute('aria-label','Software Update, '+v.version)}}).catch(()=>{if(session===versionSession){version.textContent='Unavailable';version.setAttribute('aria-label','Software Update, version unavailable')}});
 startReleaseChecks(versionSession,version);
 updateHeaderAvatar();
 $('notice').hidden=true;
 const noticeSession=session;import('./operations.js').then(m=>{if(session===noticeSession)m.updateNoticeBadge(noticeSession)});
 let stop=$('stop-status');
 if(!stop){
  stop=el('button','','header-stop');stop.type='button';stop.id='stop-status';$('profile').before(stop);
  stop.onclick=()=>openEmergencyStop(session,stop);
  stop.addEventListener('stop-refresh',()=>request('/api/health/global').then(v=>{
   stop.dataset.state=v.GlobalStop?'active':'inactive';stop.title='Emergency Stop '+stop.dataset.state;
  }).catch(()=>{stop.dataset.state='unknown'}));
  stop.append(iconNode('stop'),el('span','','stop-label'));
 }
 stop.hidden=!(session.permissions.panels&&session.permissions.monitoring);
 if(!stop.hidden){
  const label=stop.querySelector('.stop-label');
  const setStop=(state,text)=>{stop.dataset.state=state;label.textContent='Stop';stop.title=text;stop.setAttribute('aria-label',text)};
  setStop('unknown','Stop unknown');
  const current=session;
  request('/api/health/global').then(data=>{
   if(session!==current||typeof data.GlobalStop!=='boolean')return;
   setStop(data.GlobalStop?'active':'inactive',data.GlobalStop?'Emergency Stop active':'Emergency Stop inactive');
  }).catch(()=>{});
 }

 $('crumb').textContent=selected?selected[1]:'Access denied';
 main.replaceChildren();
 if(!selected){main.append(stateCard('Unavailable','This page is not available to your account.'));return}
 const head=el('div','','page-head');head.append(el('h1',selected[1]));main.append(head);
 if(panelRoute){
  const ticket=generation,area=el('section','','panel-overview-workspace');main.append(area);area.append(el('p','Loading…','muted'));
  const tab=panelRoute[2]||'overview',label=tab[0].toUpperCase()+tab.slice(1);
  if(panelRoute[3]&&tab!=='clients'){area.replaceChildren(stateCard('Unavailable','Invalid panel route.'));return}
  head.querySelector('h1').textContent=tab==='traffic'?'Panel Traffic':tab==='overview'?'Panel Overview':'Panel '+label;$('crumb').textContent='Panels / '+label;
  import('./panel-overview.js').then(({mountPanelOverview})=>{if(ticket!==generation||!area.isConnected)return;area.replaceChildren();disposeDashboard=mountPanelOverview(area,Number(panelRoute[1]),session,refreshSession,head,tab,panelRoute[3]||'')}).catch(()=>{if(area.isConnected)area.replaceChildren(stateCard('Unavailable','Panel overview unavailable.'))});return;
 }
 if(selected[0]==='overview'){
  const ticket=generation;const area=el('div','','dashboard');main.append(area);
  area.append(el('p','Loading…','muted'));
  import('./dashboard.js').then(({mountDashboard})=>{if(ticket!==generation||!area.isConnected)return;area.replaceChildren();disposeDashboard=mountDashboard(area,session.permissions,refreshSession,head)}).catch(()=>{if(area.isConnected)area.replaceChildren(stateCard('Unavailable','Dashboard could not be loaded.'))});return;
 }
 if(['profile','admins','security','settings','telegram','support','templates','backup'].includes(selected[0])){
  const ticket=generation,area=el('section','','system-workspace');main.append(area);area.append(el('p','Loading…','muted'));
  import('./system-settings.js').then(({mountSystem})=>{if(ticket!==generation||!area.isConnected)return;area.replaceChildren();disposeDashboard=mountSystem(area,selected[0],session,head)}).catch(()=>{if(area.isConnected)area.replaceChildren(stateCard('Unavailable','System workspace unavailable.'))});return;
 }
 if(['groups','panels','inbounds','clients'].includes(selected[0])){
  const ticket=generation,area=el('section','','vpn-workspace');main.append(area);area.append(el('p','Loading…','muted'));
  import('./vpn.js').then(({mountVPN})=>{if(ticket!==generation||!area.isConnected)return;area.replaceChildren();disposeDashboard=mountVPN(area,selected[0],session,head,refreshSession)}).catch(()=>{if(area.isConnected)area.replaceChildren(stateCard('Unavailable','Unable to load this workspace.'))});return;
 }
 if(['operations','allocation','notifications'].includes(selected[0])){
  const ticket=generation,area=el('section','','ops-workspace');main.append(area);area.append(el('p','Loading…','muted'));
  import('./operations.js').then(({mountOperations})=>{if(ticket!==generation||!area.isConnected)return;area.replaceChildren();disposeDashboard=mountOperations(area,selected[0],session,head)}).catch(()=>{if(area.isConnected)area.replaceChildren(stateCard('Unavailable','Operations workspace unavailable.'))});return;
 }
 if(['customers','plans','orders','renewals','redeem','wallet','transactions','topups','accounts'].includes(selected[0])){
  const ticket=generation,area=el('section','','shop-workspace vpn-workspace');main.append(area);area.append(el('p','Loading…','muted'));
  import('./shop.js').then(({mountShop})=>{if(ticket!==generation||!area.isConnected)return;area.replaceChildren();disposeDashboard=mountShop(area,selected[0],session,head)}).catch(()=>{if(area.isConnected)area.replaceChildren(stateCard('Unavailable','Unable to load this workspace.'))});return;
 }
 if(['health','sync','transfers','features'].includes(selected[0])){
  const ticket=generation,area=el('section','','observed-workspace');main.append(area);area.append(el('p','Loading…','muted'));
  import('./observed-workspaces.js').then(({mountObservedWorkspace})=>{if(ticket!==generation||!area.isConnected)return;area.replaceChildren();disposeDashboard=mountObservedWorkspace(area,selected[0],session,head)}).catch(()=>{if(area.isConnected)area.replaceChildren(stateCard('Unavailable','Workspace unavailable.'))});return;
 }
 const card=cardSurface(el('section','','card'),{kind:'section'});main.append(card);
 if(selected[0]==='settings'){
  const label=el('label','Resource profile '),select=el('select');
  for(const name of [...Object.keys(profiles),'Custom']){const option=el('option',name);option.value=name;select.append(option)}
  let saved=pref('console-profile','Standard');if(!validProfile(saved))saved='Standard';
  select.value=saved;label.append(select);card.append(label,el('p','Display preferences only. Security and financial protections remain enabled.','muted'));
  select.onchange=async()=>{if(await confirmDialog('Change display profile?',select.value)){save('console-profile',select.value);saved=select.value}else select.value=saved};return;
 }
 if(selected[0]==='overview'&&['keys','renewals','customers','payments','wallet','panels','monitoring'].every(p=>session.permissions[p])){
  const ticket=++generation;card.append(el('p','Loading…'));
  request('/api/recovery/overview').then(data=>{if(ticket!==generation||!card.isConnected)return;card.replaceChildren(el('h2','Operations summary'));const grid=el('div','','grid');for(const [key,value] of Object.entries(data)){const item=cardSurface(el('div','','card'),{kind:'metric'});item.append(cardHeader(el('h3',key.replaceAll('_',' '))),el('strong',String(value),'dash-value'));grid.append(item)}card.append(grid)}).catch(()=>{if(card.isConnected)card.replaceChildren(stateCard('Unavailable','Unable to load the summary.'))});return;
 }
 card.append(el('h2','Workspace'),el('p','This screen is reserved for a later integration.','muted'));
}
async function refreshSession(){
 const previous=session;if(!previous)return;
 const check=++sessionCheck;
 try{
  const current=await request('/api/console/session');
  if(check!==sessionCheck||session!==previous)return;
  // Keep the mounted workspace and its dialogs intact for ordinary refreshes.
  if(current.role===previous.role&&current.csrf===previous.csrf&&
     JSON.stringify(current.permissions)===JSON.stringify(previous.permissions))return;
  closeProtectedDialogs();session=current;generation++;render();
 }catch(e){
  if(check===sessionCheck&&session===previous&&(e.status===401||e.status===403))login();
  // A transient connection failure must not discard an open form.
 }
}
async function start(){
 sessionCheck++;
 const ticket=++generation;
 try{const current=await request('/api/console/session');if(ticket!==generation)return;session=current;render()}
 catch{if(ticket===generation)login()}
}
window.addEventListener('hashchange',start);
window.addEventListener('focus',refreshSession);
start();
