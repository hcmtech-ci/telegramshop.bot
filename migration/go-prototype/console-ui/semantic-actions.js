// Shared presentation vocabulary. Unknown labels keep their component styling.
const rules=[
 ['purple',/^(unlimited|custom|special)\b/i],
 ['gray',/^(cancel|close|back|inactive|dismiss)\b/i],
 ['red',/^(delete|reject|disable|revoke|debit|remove|sign out)\b/i],
 ['amber',/^(reset|replace|retry|warning|pending|pause)\b/i],
 ['green',/^(add|create|enable|approve|credit|issue|generate|resume)\b/i],
 ['blue',/^(edit|preview|view|details|show details|update|review|manage|open|history|connection)\b/i],
 ['teal',/^(save|done|confirm|apply|sign in|verify|review and save)\b/i]
];
export function semanticTone(label){
 const text=String(label||'').trim().replace(/\s+/g,' ');
 return rules.find(([,pattern])=>pattern.test(text))?.[0]||'';
}
const targets='button,a[role=button],input[type=submit],input[type=button],.profile-menu a,.hc-status';
function update(node){
 if(!(node instanceof Element)||!node.matches(targets))return;
 if(node.closest('#sidebar')||node.matches('.management-view-switcher button,[role=tab]'))return;
 let tone;
 if(node.matches('.hc-status')){
  // Existing explicit status styles retain precedence.
  if(node.dataset.state&&node.dataset.state!=='neutral'){delete node.dataset.statusTone;return}
  const label=node.textContent.trim();
  tone=/^(active|enabled|completed|approved)\b/i.test(label)?'green':
   /^(inactive|disabled|offline|unknown|unavailable)\b/i.test(label)?'gray':
   /^(failed|rejected|revoked)\b/i.test(label)?'red':semanticTone(label);
  if(!['green','amber','red','gray','purple'].includes(tone))return;
  node.dataset.statusTone=tone;return;
 }
 const label=node.getAttribute('aria-label')||node.getAttribute('title')||node.textContent||node.value;
 tone=semanticTone(label);
 if(node.dataset.variant==='danger')tone='red';
 if(!tone&&node.dataset.variant==='primary')tone='teal';
 if(tone)node.dataset.actionTone=tone;else delete node.dataset.actionTone;
}
export function setupSemanticActions(){
 const scan=n=>{if(!(n instanceof Element))return;update(n);n.querySelectorAll(targets).forEach(update)};
 scan(document.body);
 new MutationObserver(records=>{
  for(const r of records){
   if(r.type==='attributes'){update(r.target);continue}
   const parent=r.target instanceof Element?r.target:r.target.parentElement;
   if(parent)update(parent.closest(targets));
   for(const n of r.addedNodes)scan(n);
  }
 }).observe(document.body,{subtree:true,childList:true,characterData:true,attributes:true,
  attributeFilter:['aria-label','title','disabled','data-variant','data-state']});
}
