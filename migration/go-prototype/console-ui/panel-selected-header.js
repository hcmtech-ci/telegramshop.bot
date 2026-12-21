import {iconNode} from './icons.js';
import {element as el} from './components.js';
import {button} from './buttons.js';
export function panelHealth(report,id,now=Date.now()/1000){
 const at=report?.Latest?.At,interval=report?.Policy?.Interval;
 if(!report||String(report.Panel)!==String(id)||!Number.isFinite(at)||at<=0)return {state:'Unavailable',fresh:false};
 const fresh=report.Fresh===true&&Number.isFinite(interval)&&interval>0&&at<=now&&now-at<=2*interval;
 return {state:fresh?(report.Latest.State||'Unknown'):'Stale',fresh,at,expires: fresh?at+2*interval:null};
}
export function PanelSelectedHeader(panel,group,{report=null,onRefresh,onManage}={}){
 const header=el('div','','panel-selected-header'),identity=el('div','','panel-selected-identity');
 const name=el('h2',panel?.name||'Panel #'+(panel?.id??'Unavailable'));
 const code=group?.country_code?.toLowerCase();
 if(code&&/^[a-z]{2}$/.test(code)){const flag=el('img','','panel-overview-flag');flag.src='./flags/'+code+'.svg';flag.alt='';flag.onerror=()=>flag.remove();name.prepend(flag)}
 const health=panelHealth(report,panel?.id),line=el('p','','panel-header-health');
 function update(){
  const h=panelHealth(report,panel?.id);
  const badge=el('span',h.state,'panel-health-badge');
  line.replaceChildren(badge);
  if(h.at)line.append(el('span',(h.fresh?'Observed ':'Last observed ')+new Date(h.at*1000).toLocaleString(),'panel-health-time'));
  line.dataset.state=h.fresh?h.state:'unavailable';
 }
 update();
 let timer=null;
 if(health.expires)timer=setTimeout(()=>{if(line.isConnected)update()},Math.max(1,(health.expires-Date.now()/1000)*1000+1000));
 header.dispose=()=>clearTimeout(timer);
 const back=el('a','‹','panel-header-back');back.href='#panels';back.setAttribute('aria-label','Back to panels');
 const info=el('details','','panel-header-info'),summary=el('summary','ⓘ');summary.setAttribute('aria-label','Panel health information');
 info.append(summary,el('p','Health uses the latest verified panel observation. Stale observations do not confirm connectivity.'));
 identity.append(name,el('p','Server group: '+(group?.display_name||'Unassigned or unavailable'),'muted'),line,info);header.append(back);
 const actions=el('div','','panel-header-actions');
 for(const [label,fn,variant] of [['Refresh',onRefresh,'secondary'],['Manage Panel',onManage,'primary']]){
  if(!fn)continue;const b=button(label,{variant});b.onclick=fn;
  if(label==='Refresh'){b.classList.add('panel-refresh-button');b.setAttribute('aria-label','Refresh panel');b.title='Refresh panel';const icon=el('span','↻');icon.setAttribute('aria-hidden','true');const text=el('span','Refresh','panel-refresh-label');b.replaceChildren(icon,text)}
  if(label==='Manage Panel'){b.classList.add('panel-manage-button');b.setAttribute('aria-label','Manage Panel');b.title='Manage Panel';b.replaceChildren(iconNode('settings'),el('span',label,'panel-manage-label'))} actions.append(b);
 }
 header.append(identity,actions);return header;
}

export function replacePanelHeader(host,header){
 host.firstElementChild?.dispose?.();host.replaceChildren(...(header?[header]:[]));
}
