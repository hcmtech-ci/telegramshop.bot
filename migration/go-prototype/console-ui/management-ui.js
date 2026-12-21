// Shared management-page primitives. Callers supply authorized actions and
// retain their existing server-side confirmation and permission checks.
import {element as el} from './components.js';
import {button} from './buttons.js';
import {iconNode,actionIconName} from './icons.js';
import {semanticTone} from './semantic-actions.js';

export function ManagementButton(label,{icon='',variant='outline',iconOnly=false,onClick}={}){
 const b=iconOnly?button(label,{variant:'icon',icon:' '}):button(label,{variant});
 if(icon){const mark=iconNode(icon);mark.classList.add('management-icon');
  if(iconOnly)b.replaceChildren(mark);else b.replaceChildren(mark,el('span',label,'button-label'))}
 if(variant==='primary'&&icon==='add'&&!iconOnly)b.classList.add('management-mobile-icon');
 if(iconOnly){b.setAttribute('aria-label',label);b.title=label}
 else {b.classList.add('management-labeled');b.setAttribute('aria-label',label);b.title=label}
 b.onclick=onClick||null;return b;
}

// Refresh status is local to this view. Observation time is shown separately
// when the API supplies it; a successful fetch does not make old data fresh.
// Shared single-row subnavigation with optional mobile secondary sections.
export function CompactUnderlineTabs(items,value,onChange,{label='Sections',panel=null}={}){
 const bar=el('div','','compact-underline-tabs');bar.setAttribute('role','tablist');bar.setAttribute('aria-label',label);
 for(const item of items){
  const b=button(item.label,{variant:'ghost'});b.classList.add('compact-underline-tab');
  if(item.inMore)b.classList.add('tab-in-more');
  b.dataset.tab=item.id;b.setAttribute('role','tab');b.setAttribute('aria-selected',String(item.id===value));b.tabIndex=item.id===value?0:-1;
  if(panel){b.id=panel+'-tab-'+item.id;b.setAttribute('aria-controls',panel)}
  b.textContent=item.label;b.onclick=()=>{if(item.id!==value)onChange(item.id)};bar.append(b);
 }
 const extra=items.filter(x=>x.inMore);
 if(extra.length){
  const more=el('details','','compact-tabs-more'),summary=el('summary'),selected=extra.find(x=>x.id===value);
  summary.textContent=selected?'More \u00b7 '+(selected.compact||selected.label):'More';
  summary.setAttribute('aria-label',selected?'More sections, current '+selected.label:'More sections');
  if(selected)more.dataset.active='true';
  const menu=el('div','','compact-tabs-menu');
  for(const item of extra){
   const b=button(item.label,{variant:'ghost'});b.textContent=item.label;b.dataset.tab=item.id;
   b.setAttribute('aria-pressed',String(item.id===value));if(panel)b.setAttribute('aria-controls',panel);
   b.onclick=()=>{more.open=false;if(item.id!==value)onChange(item.id);else summary.focus()};menu.append(b);
  }
  more.append(summary,menu);bar.append(more);
  more.addEventListener('focusout',e=>{if(!more.contains(e.relatedTarget))more.open=false});
  more.addEventListener('keydown',e=>{if(e.key==='Escape'){e.preventDefault();more.open=false;summary.focus()}});
 }
 bar.onkeydown=e=>{
  if(!['ArrowLeft','ArrowRight','Home','End'].includes(e.key)||e.target.closest('.compact-tabs-menu'))return;
  const buttons=[...bar.querySelectorAll('[role=tab],.compact-tabs-more summary')].filter(b=>b.getClientRects().length),i=buttons.indexOf(document.activeElement);if(i<0)return;
  const n=e.key==='Home'?0:e.key==='End'?buttons.length-1:(i+(e.key==='ArrowRight'?1:-1)+buttons.length)%buttons.length;
  e.preventDefault();buttons[n].focus();if(buttons[n].dataset.tab)onChange(buttons[n].dataset.tab);
 };
 return bar;
}

export function DataFreshnessIndicator(refresh){
 const wrap=el('div','','management-freshness'),info=el('details','','freshness-info'),summary=el('summary'),symbol=el('span','','freshness-symbol'),label=el('span','','freshness-label'),popover=el('div','','freshness-popover');
 symbol.setAttribute('aria-hidden','true');
 const mobileRefresh=el('span','','freshness-mobile-refresh');mobileRefresh.append(iconNode('refresh'));
 const refreshAction=button('Refresh data',{variant:'secondary'});refreshAction.onclick=()=>{info.open=false;if(!refresh.disabled)refresh.click()};
 summary.append(mobileRefresh,symbol,label);info.append(summary,popover);wrap.append(refresh,info);
 let last=null,observed=null,timer=null,state='unavailable';
 const names={fresh:'Fresh',stale:'Stale',loading:'Loading',unavailable:'Unavailable'},marks={fresh:'\u2713',stale:'!',loading:'\u2026',unavailable:'\u2013'};
 const format=d=>d?d.toLocaleString(undefined,{dateStyle:'medium',timeStyle:'long'}):'Unavailable';
 function paint(){
  wrap.dataset.state=state;symbol.textContent=marks[state];label.textContent=names[state];
  const text=names[state]+' \u00b7 Last successful refresh: '+format(last)+(observed?' \u00b7 Source observation: '+format(observed):'');
  summary.setAttribute('aria-label','Refresh and data freshness: '+text);summary.title=text;refresh.title='Refresh \u00b7 '+text;
  popover.replaceChildren(el('strong',names[state]),el('p','Last successful refresh: '+format(last)));
  if(observed)popover.append(el('p','Source observation: '+format(observed)));popover.append(refreshAction);
 }
 function update(next,at=null,source=null){
  clearTimeout(timer);state=names[next]?next:'unavailable';
  if(state==='fresh'||state==='stale'){
   const parsed=at==null?new Date():new Date(at);if(Number.isNaN(parsed.getTime())){state='unavailable';paint();return}
   last=parsed;const obs=source==null?null:new Date(source);observed=obs&&!Number.isNaN(obs.getTime())?obs:null;
   if(state==='fresh'){
    const age=Date.now()-last.getTime();if(age>=120000)state='stale';
    else timer=setTimeout(()=>{state='stale';paint()},Math.max(1,120000-age));
   }
  }
  paint();
 }
 update('unavailable');return {element:wrap,update,dispose(){clearTimeout(timer);info.open=false}};
}

export function PageToolbar(head,{onRefresh,primary}={}){
 head.classList.add('management-page-toolbar');
 const actions=el('div','','management-title-actions');
 let freshness=null;
 if(onRefresh){freshness=DataFreshnessIndicator(ManagementButton('Refresh',{icon:'refresh',iconOnly:true,onClick:onRefresh}));actions.append(freshness.element)}
 if(primary)actions.append(ManagementButton(primary.label,{icon:primary.icon||'add',variant:'primary',onClick:primary.onClick}));
 head.append(actions);
 return {actions,freshness,dispose(){freshness?.dispose();actions.remove();head.classList.remove('management-page-toolbar')}};
}

export function ViewSwitcher(value,onChange){
 const group=el('div','','management-view-switcher');group.setAttribute('role','group');group.setAttribute('aria-label','Display view');
 for(const [id,label,icon] of [['cards','Cards','cards'],['list','List','list']]){
  const b=button(label,{variant:'toggle',pressed:value===id}),face=el('span','','management-view-face');
  b.setAttribute('aria-label',label+' view');b.title=label+' view';
  face.append(iconNode(icon),el('span',label,'management-view-label'));b.replaceChildren(face);
  b.onclick=()=>{if(value!==id)onChange(id)};group.append(b);
 }return group;
}

export function CompactActionBar(...items){
 const bar=el('div','','management-action-bar');bar.append(...items.filter(Boolean));return bar;
}

// Search is hosted beside the page title when available. On small screens
// the input opens on demand without reserving a permanent toolbar row.
export function SearchControl(input,onSearch){
 const wrap=el('div','','management-search-control'),form=el('form','','management-search-form');
 form.setAttribute('role','search');form.setAttribute('aria-label',input.getAttribute('aria-label')||'Search');
 const toggle=ManagementButton('Open search',{icon:'search',iconOnly:true,onClick:()=>setOpen(true)});
 const submit=ManagementButton('Run search',{icon:'search',iconOnly:true});submit.type='submit';
 const close=ManagementButton('Clear search',{icon:'close',iconOnly:true,onClick:()=>{
  const hadValue=input.value!=='';input.value='';setOpen(false);
  if(hadValue)onSearch?.();
 }});
 function setOpen(open){
  wrap.classList.toggle('search-open',open);toggle.setAttribute('aria-expanded',String(open));
  if(open)input.focus();else toggle.focus();
 }
 toggle.setAttribute('aria-expanded','false');
 if(input.value)toggle.classList.add('search-has-value');
 form.append(input,submit,close);wrap.append(toggle,form);
 form.onsubmit=e=>{e.preventDefault();onSearch?.()};
 // Existing callers may provide an Enter handler. Avoid submitting twice.
 input.addEventListener('keydown',e=>{if(e.key==='Escape'){e.preventDefault();e.stopPropagation();setOpen(false)}});
 return wrap;
}

export function FilterToolbar({controls=[],search=null,onSearch,onFilter,context=null,titleBar=null}={}){
 const bar=el('div','','management-filter-toolbar'),fields=el('div','','management-filter-fields');
 if(search){
  const control=SearchControl(search,onSearch);
  const actions=titleBar?.querySelector('.management-title-actions');
  if(actions){
   const previous=actions.querySelector('.management-search-control'),focused=previous?.contains(document.activeElement);
   previous?.remove();actions.prepend(control);
   if(focused)queueMicrotask(()=>control.querySelector('button')?.focus());
  }else fields.append(control);
 }
 fields.append(...controls);
 if(onFilter){
  const filter=ManagementButton('Filters',{icon:'filter',iconOnly:!!titleBar,onClick:onFilter});
  const actions=titleBar?.querySelector('.management-title-actions');
  if(actions){
   actions.querySelector('.management-header-filter')?.remove();filter.classList.add('management-header-filter');
   actions.insertBefore(filter,actions.children[1]||null);
  }else fields.append(filter);
 }
 bar.append(fields);
 if(context)bar.append(context);
 return bar;
}

export function OverflowMenu(label,items){
 const menu=el('details','','management-overflow'),summary=el('summary');
 summary.setAttribute('aria-label',label);summary.title=label;summary.append(iconNode('more'));
 const list=el('div','','management-overflow-items');
 for(const {label:text,onClick,danger} of items){
   const b=button(text,{variant:'ghost'}),name=el('span',text,'management-action-label');
   b.replaceChildren(iconNode(actionIconName(text)),name);
   const tone=danger?'red':semanticTone(text)||(/^resume\b/i.test(text)?'green':/^pause\b/i.test(text)?'amber':/^connection\b/i.test(text)?'blue':'');
   if(tone)b.dataset.actionTone=tone;
   if(danger)b.classList.add('management-danger');
  b.onclick=()=>{menu.open=false;onClick()};list.append(b);
 }
 menu.append(summary,list);
 menu.addEventListener('focusout',e=>{if(!menu.contains(e.relatedTarget))menu.open=false});
 menu.addEventListener('keydown',e=>{if(e.key==='Escape'&&menu.open){e.preventDefault();menu.open=false;summary.focus()}});
 return menu;
}
