import {iconNode} from './icons.js';
const popups='#profile,.management-overflow,.compact-tabs-more,.freshness-info,.panel-tab-more,.panel-header-info,.traffic-info';
const content=':scope > :is(.profile-menu,.management-overflow-items,.compact-tabs-menu,.freshness-popover,.panel-tab-menu,.panel-header-popover,.traffic-popover,.traffic-info-content,p)';
export function setupOverlayPresentation(){
 const menu=document.querySelector('#profile .profile-menu');
 if(menu)for(const [selector,icon] of [['a[href="#profile"]','clients'],['a[href="#security"]','shield'],['#appearance-open','appearance'],['#signout','logout']]){
  const item=menu.querySelector(selector);if(item)item.prepend(iconNode(icon));
 }
 const locate=d=>{
  if(!(d instanceof HTMLDetailsElement)||!d.matches(popups))return;
  d.dataset.adminPopup='';
  const p=d.querySelector(content);if(!p)return;
  if(!d.open){d.removeAttribute('data-popup-up');p.style.removeProperty('--popup-shift');p.style.removeProperty('--popup-height');return}
  p.style.setProperty('--popup-shift','0px');p.style.removeProperty('--popup-height');d.removeAttribute('data-popup-up');
  const r=p.getBoundingClientRect(),anchor=d.getBoundingClientRect(),margin=10;
  const up=r.bottom>innerHeight-margin&&anchor.top>innerHeight-anchor.bottom;
  if(up)d.dataset.popupUp='true';
  const room=up?anchor.top-margin:innerHeight-anchor.bottom-margin;
  p.style.setProperty('--popup-height',Math.max(80,Math.min(innerHeight*.7,room))+'px');
  const shift=r.left<margin?margin-r.left:r.right>innerWidth-margin?innerWidth-margin-r.right:0;
  p.style.setProperty('--popup-shift',shift+'px');
 };
 document.addEventListener('toggle',e=>locate(e.target),true);
 document.addEventListener('keydown',e=>{
  if(e.key!=='Escape')return;
  if(document.querySelector('dialog[open]'))return;
  const d=e.target.closest?.(popups)||[...document.querySelectorAll(popups)].find(n=>n.open);
  if(d?.open){e.preventDefault();d.open=false;d.querySelector(':scope > summary')?.focus()}
 });
 document.addEventListener('pointerdown',e=>{
  for(const d of document.querySelectorAll(popups))if(d.open&&!d.contains(e.target))d.open=false;
 });
 let pending=false;
 const refresh=()=>{if(pending)return;pending=true;requestAnimationFrame(()=>{pending=false;document.querySelectorAll(popups).forEach(d=>{if(d.open)locate(d)})})};
 window.addEventListener('resize',refresh);document.addEventListener('scroll',refresh,true);
}
export function AuditRecords(headers,rows){
 const wrap=document.createElement('div');wrap.className='admin-audit-wrap';
 const table=document.createElement('table');table.className='admin-audit-table';
 const head=table.createTHead().insertRow();
 for(const label of headers){const th=document.createElement('th');th.scope='col';th.textContent=label;head.append(th)}
 const body=table.createTBody();
 for(const row of rows){const tr=body.insertRow();row.forEach((v,i)=>{const td=tr.insertCell();td.dataset.label=headers[i]||'';td.textContent=String(v??'Unavailable')})}
 wrap.append(table);return wrap;
}