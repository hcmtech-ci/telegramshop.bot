import {element as el} from './components.js';
import {iconNode} from './icons.js';
import {button} from './buttons.js';
export function signInForm(onSubmit){
 const page=el('section','','signin-page'),brand=el('div','','signin-brand'),mark=el('div','','signin-mark');
 mark.append(iconNode('panels'));brand.append(mark,el('strong','HCM Manager'));
 const side=el('div','','signin-form-side'),form=el('form','','signin-form');
 form.append(el('h1','Admin sign in'));
 for(const [name,label,type,icon] of [['username','Username','text','clients'],['password','Password','password','lock'],['factor','Authenticator code (if enabled)','text','shield']]){
  const wrap=el('div','','signin-field'),caption=el('label',label),input=el('input');
  input.id='signin-'+name;caption.htmlFor=input.id;input.name=name;input.type=type;
  input.autocomplete=name==='password'?'current-password':name==='username'?'username':'one-time-code';
  input.placeholder=name==='username'?'Enter username':name==='password'?'Enter password':'6-digit code';
  if(name!=='factor')input.required=true;
  if(name==='factor'){input.inputMode='numeric';input.maxLength=6}
  const box=el('div','','signin-input');box.append(iconNode(icon),input);
  if(name==='password'){
   const toggle=button('Show password',{variant:'secondary'});toggle.type='button';toggle.textContent='Show';toggle.setAttribute('aria-label','Show password');
   toggle.onclick=()=>{const show=input.type==='password';input.type=show?'text':'password';toggle.textContent=show?'Hide':'Show';toggle.setAttribute('aria-label',show?'Hide password':'Show password');toggle.setAttribute('aria-pressed',String(show))};box.append(toggle);
  }
  wrap.append(caption,box);form.append(wrap);
 }
 const submit=button('Sign in',{variant:'primary'});submit.type='submit';form.append(submit);
 const error=el('p','','signin-error');error.setAttribute('role','alert');form.append(error);
 form.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;submit.disabled=true;submit.setAttribute('aria-busy','true');error.textContent='';
  try{await onSubmit(form);form.reset()}catch{error.textContent='Sign in failed. Check your credentials and try again.'}
  finally{submit.disabled=false;submit.removeAttribute('aria-busy')}
 };
 side.append(form);page.append(brand,side);return page;
}
