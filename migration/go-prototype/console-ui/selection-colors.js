// Presentation only. Control values and interaction remain owned by their components.
import {semanticTone} from './semantic-actions.js';
const selector='select,option,input[type=checkbox],input[type=radio],label,button[aria-pressed],button[role=tab],[role=option],[role=radio],[role=switch]';
export function selectionTone(label){
 const text=String(label||'').trim().replace(/\s+/g,' ');
 return semanticTone(text)||(/^(disabled|unavailable|offline|unknown|none)\b/i.test(text)?'gray':
  /^(update)\b/i.test(text)?'blue':/^(enabled|approved|active)\b/i.test(text)?'green':
  /^(revoked)\b/i.test(text)?'red':/^(needs reconciliation)\b/i.test(text)?'amber':'teal');
}
function caption(el){
 if(el.tagName==='SELECT')return el.selectedOptions[0]?.textContent||'';
 if(el.tagName==='OPTION')return el.textContent;
 if(el.matches('input'))return el.getAttribute('aria-label')||[...(el.labels||[])].map(l=>l.textContent).join(' ')||el.value;
 if(el.tagName==='LABEL')return el.textContent;
 return el.getAttribute('aria-label')||el.textContent;
}
function update(el){
 if(!(el instanceof Element)||!el.matches(selector))return;
 if(el.tagName==='LABEL'&&!el.querySelector('input[type=checkbox],input[type=radio]')&&!el.control?.matches('input[type=checkbox],input[type=radio]'))return;
 el.dataset.selectionTone=selectionTone(caption(el));
}
export function setupSelectionColors(){
 const scan=root=>{if(!(root instanceof Element))return;update(root);root.querySelectorAll(selector).forEach(update)};
 scan(document.body);
 const observer=new MutationObserver(records=>{
  for(const record of records){
   if(record.type==='attributes'){update(record.target);continue}
   const target=record.target instanceof Element?record.target:record.target.parentElement;
   if(target){update(target.closest(selector));if(target.closest('select'))update(target.closest('select'));if(target.closest('label'))update(target.closest('label'))}
   for(const node of record.addedNodes)if(node instanceof Element)scan(node);
  }
 });
 observer.observe(document.body,{subtree:true,childList:true,characterData:true,attributes:true,attributeFilter:['aria-label','aria-pressed','aria-selected','aria-checked','disabled','selected','value']});
 const sync=e=>{update(e.target);if(e.target instanceof Element){update(e.target.closest('select'));update(e.target.closest('label'));if(e.target.labels)for(const label of e.target.labels)update(label)}};
 document.addEventListener('change',sync,true);document.addEventListener('input',sync,true);
}
