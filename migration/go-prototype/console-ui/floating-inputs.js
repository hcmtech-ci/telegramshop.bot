import {iconNode} from './icons.js';
const types='input,select,textarea';
const excluded='[type=hidden],[type=checkbox],[type=radio],[type=range],[type=file],[type=button],[type=submit],[type=reset],[type=color]';
function fieldIcon(control,label){
 const type=control.type||'',text=(label+' '+(control.name||'')).toLowerCase();
 if(type==='password'||/password|credential|secret|token/.test(text))return 'lock';
 if(/authenticator|security|recovery|permission|code/.test(text))return 'shield';
 if(type==='date'||type==='datetime-local'||type==='time'||/date|expiry|validity|days|time/.test(text))return 'clock';
 if(type==='search'||/search/.test(text))return 'search';
 if(type==='url'||/url|host|endpoint/.test(text))return 'network';
 if(control.tagName==='SELECT')return 'layers';
 if(type==='number'||/quota|price|amount|balance|wallet|capacity|limit|gb|mmk/.test(text))return 'storage';
 if(/user|name|customer|admin|profile|telegram/.test(text))return 'clients';
 if(/reason|message|description|instruction|note/.test(text)||control.tagName==='TEXTAREA')return 'edit';
 return 'edit';
}
function enhance(control){
 if(!(control instanceof HTMLElement)||!control.matches(types)||control.matches(excluded)||
    control.closest('.signin-field,.image-picker,#appearance,[data-floating-field],.country-picker,.result-credential')||control.dataset.floatingReady)return;
 let label=control.closest('label'),caption='';
 if(!label&&control.id)label=[...document.querySelectorAll('label[for]')].find(l=>l.htmlFor===control.id);
 if(label){
  if(!label.contains(control)||label.querySelectorAll(types).length!==1)return;
  const textNodes=[...label.childNodes].filter(n=>n.nodeType===Node.TEXT_NODE&&n.textContent.trim());
  if(!textNodes.length)return;
  caption=textNodes.map(n=>n.textContent.trim()).join(' ');
  const title=document.createElement('span');title.className='floating-caption';title.textContent=caption;
  textNodes[0].replaceWith(title);for(const n of textNodes.slice(1))n.remove();
 }else{
  caption=control.getAttribute('aria-label')||control.placeholder||control.name;
  if(!caption)return;
  label=document.createElement('label');control.before(label);label.append(control);
  const title=document.createElement('span');title.className='floating-caption';title.textContent=caption;label.prepend(title);
 }
 label.dataset.floatingField='';control.dataset.floatingReady='true';
 if(caption.length>32)label.dataset.longCaption='true';
 const mark=iconNode(fieldIcon(control,caption));mark.classList.add('floating-icon');control.before(mark);
 if(control.type==='password'){
  const toggle=document.createElement('button');toggle.type='button';toggle.className='floating-password-toggle';
  toggle.append(iconNode('eye'));toggle.setAttribute('aria-label','Show password');
  toggle.onclick=e=>{e.preventDefault();e.stopPropagation();const show=control.type==='password';control.type=show?'text':'password';toggle.replaceChildren(iconNode(show?'eyeOff':'eye'));toggle.setAttribute('aria-label',show?'Hide password':'Show password');toggle.setAttribute('aria-pressed',String(show))};
  label.append(toggle);label.classList.add('floating-password');
 }
}
export function setupFloatingInputs(){
 const scan=node=>{if(!(node instanceof Element))return;if(node.matches(types))enhance(node);node.querySelectorAll(types).forEach(enhance)};
 scan(document.body);
 new MutationObserver(records=>{for(const r of records)for(const n of r.addedNodes)scan(n)}).observe(document.body,{childList:true,subtree:true});
}
