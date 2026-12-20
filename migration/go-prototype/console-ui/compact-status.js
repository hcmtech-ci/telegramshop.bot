// Shared status summary. Missing counts remain unavailable.
import {element as el} from './components.js';

export function StatusSummarySheet(rows,trigger,{title='Operation status'}={}){
 const dialog=el('dialog','','status-summary-sheet'),heading=el('h2',title);
 heading.id='status-'+crypto.randomUUID();dialog.setAttribute('aria-labelledby',heading.id);
 const close=el('button','Close');close.type='button';close.className='status-sheet-close';
 close.setAttribute('aria-label','Close '+title);close.textContent='×';close.onclick=()=>dialog.close();
 const header=el('div','','status-sheet-header');header.append(heading,close);
 dialog.append(header,statusRows(rows));document.body.append(dialog);
 const locationAtOpen=location.href;
 const restoreFocus=(attempt=0)=>{
  if(location.href!==locationAtOpen||document.querySelector('dialog[open]'))return;
  const target=trigger?.isConnected?trigger:[...document.querySelectorAll('.status-bar-trigger')].find(x=>x.dataset.summaryTitle===title);
  if(target){target.focus();return}
  if(attempt<10)setTimeout(()=>restoreFocus(attempt+1),100);
 };
 dialog.addEventListener('cancel',event=>{event.preventDefault();dialog.close();restoreFocus()});
 dialog.addEventListener('close',()=>{dialog.remove();restoreFocus();
  for(const delay of [100,300,700,1200])setTimeout(()=>{
   if(document.activeElement===document.body)restoreFocus();
  },delay)},{once:true});
 dialog.showModal();return dialog;
}

function statusRows(rows){
 const list=el('dl','','status-summary-rows');
 for(const row of rows){
  const line=el('div','','status-summary-row'),name=el('dt'),dot=el('span','','status-dot');
  dot.dataset.tone=row.tone;dot.setAttribute('aria-hidden','true');
  name.append(dot,document.createTextNode(row.label));
  line.append(name,el('dd',row.value===null?'Unavailable':String(row.value)));list.append(line);
 }return list;
}

export function CompactStatusBar(items,{title='Operation status'}={}){
 const rows=items.map(x=>({...x,value:Number.isSafeInteger(x.value)&&x.value>=0?x.value:null}));
 const wrap=el('div','','compact-status-bar'),desktop=el('div','','status-bar-desktop');
 desktop.setAttribute('aria-label',title);desktop.append(statusRows(rows));
 const trigger=el('button','','status-bar-trigger');trigger.type='button';trigger.dataset.summaryTitle=title;trigger.setAttribute('aria-haspopup','dialog');
 trigger.append(el('span','Status'));
 const urgent=rows.filter(x=>['failed','recovery'].includes(x.tone)&&x.value>0);
 for(const row of urgent){
  const mark=el('span','','status-dot');mark.dataset.tone=row.tone;mark.textContent=row.tone==='failed'?'!':'↻';mark.title=row.label+': '+row.value;mark.setAttribute('aria-hidden','true');trigger.append(mark);
 }
 const attention=urgent.reduce((n,x)=>n+x.value,0);
 if(rows.some(x=>x.value===null))trigger.append(el('span','· ?'));
 else if(attention)trigger.append(el('span','· '+attention));
 trigger.setAttribute('aria-label',title+', '+rows.map(x=>x.label+': '+(x.value===null?'Unavailable':x.value)).join(', '));
 let sheet=null;trigger.onclick=()=>{if(!sheet?.open)sheet=StatusSummarySheet(rows,trigger,{title})};
 wrap.append(desktop,trigger);
 return {element:wrap,dispose(){if(sheet?.open)sheet.close()}};
}
