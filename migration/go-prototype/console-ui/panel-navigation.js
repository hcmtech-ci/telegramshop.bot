import {element as el} from './components.js';
const sections=[['overview','Overview'],['inbounds','Inbounds'],['clients','Clients'],['traffic','Traffic'],['settings','Settings']];
export function panelNavigation(id,active,permissions){
 const nav=el('div','','panel-overview-tabs');nav.setAttribute('role','navigation');nav.setAttribute('aria-label','Panel sections');
 const link=(key,label)=>{
  if(key==='clients'&&!permissions.keys){const disabled=el('span',label,'panel-tab-disabled');disabled.setAttribute('aria-disabled','true');disabled.title='Keys permission required';return disabled}
  const a=el('a',label);a.href='#panel/'+id+(key==='overview'?'':'/'+key);
  if(key===active)a.setAttribute('aria-current','page');return a;
 };
 for(const [key,label] of sections){const a=link(key,label);if(key==='traffic'||key==='settings')a.classList.add('panel-tab-secondary');nav.append(a)}
 const more=el('details','','panel-tab-more'),summary=el('summary',active==='traffic'||active==='settings'?'More · '+sections.find(([k])=>k===active)[1]:'More');
 const menu=el('div','','panel-tab-menu');for(const [key,label] of sections.slice(3))menu.append(link(key,label));
 more.append(summary,menu);more.onkeydown=e=>{if(e.key==='Escape'){e.preventDefault();more.open=false;summary.focus()}};
 more.addEventListener('focusout',e=>{if(!more.contains(e.relatedTarget))more.open=false});
 nav.append(more);return nav;
}
