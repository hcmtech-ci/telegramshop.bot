import {confirmDialog} from './components.js';

const variants=new Set(['primary','secondary','outline','ghost','icon','danger','toggle']);
export function button(label,{variant='secondary',icon='',pressed=false}={}){
 if(!variants.has(variant))throw Error('Invalid button variant');
 if(variant==='icon'&&(!label||!icon))throw Error('Icon buttons require an accessible name and icon');
 const b=document.createElement('button');b.type='button';b.dataset.variant=variant;
 if(variant==='icon'){b.setAttribute('aria-label',label);b.title=label}
 if(icon){const mark=document.createElement('span');mark.className='button-icon';mark.setAttribute('aria-hidden','true');mark.textContent=icon;b.append(mark)}
 if(variant!=='icon')b.append(document.createTextNode(label));
 if(variant==='toggle')b.setAttribute('aria-pressed',String(pressed));return b;
}

// Only one invocation may run at a time. Sensitive actions require an explicit
// confirmation in addition to the server's authorization and CSRF checks.
export function bindAction(b,action,{confirmation=null,sensitive=false,onError=()=>{},onSuccess=()=>{}}={}){
 if(sensitive&&!confirmation)throw Error('Sensitive actions require confirmation');
 let running=false;
 const run=async event=>{
  event?.preventDefault();if(running||b.disabled)return;
  running=true;const wasDisabled=b.disabled;
  let result,completed=false;
  try{
   if(confirmation&&!await confirmDialog(confirmation.title,confirmation.description))return;
   b.disabled=true;b.setAttribute('aria-busy','true');b.dataset.state='loading';
   result=await action();completed=true;b.dataset.state='success';announce('Action completed');
  }catch(error){b.dataset.state='error';announce('Action failed');onError(error)}
  finally{b.disabled=wasDisabled;b.removeAttribute('aria-busy');running=false}
  if(completed)onSuccess(result);
 };
 b.addEventListener('click',run);return ()=>b.removeEventListener('click',run);
}
export function setPressed(b,pressed){b.setAttribute('aria-pressed',String(Boolean(pressed)))}
function announce(message){
 let live=document.getElementById('button-status');
 if(!live){live=document.createElement('div');live.id='button-status';live.className='sr-only';live.setAttribute('role','status');document.body.append(live)}
 live.textContent=message;
}
