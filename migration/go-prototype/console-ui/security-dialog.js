import {iconNode} from './icons.js';

// Presentation shared by existing verification workflows. Submission and
// authorization remain with each caller.
export function presentVerification(dialog,form,error,submit){
 if(dialog.classList.contains('security-verification'))return;
 dialog.classList.add('security-verification');
 const heading=dialog.querySelector(':scope > h2'),cancel=dialog.querySelector(':scope > button:last-child');
 heading?.prepend(iconNode('security'));
 const close=document.createElement('button');close.type='button';close.className='verification-close';
 close.setAttribute('aria-label','Close verification');close.append(iconNode('close'));
 close.onclick=()=>dialog.close();heading?.after(close);
 const footer=document.createElement('div');footer.className='verification-footer';
 if(cancel){cancel.textContent='Cancel';cancel.type='button';cancel.dataset.variant='secondary';footer.append(cancel)}
 footer.append(submit);error.setAttribute('role','alert');error.setAttribute('aria-live','polite');
 form.append(error,footer);
 const password=form.querySelector('input[type=password]'),factor=form.querySelector('input[autocomplete=one-time-code]');
 if(password)password.placeholder='Enter password';
 if(factor)factor.placeholder='Code or recovery code';
 const busy=()=>{if(submit.disabled)submit.setAttribute('aria-busy','true');else submit.removeAttribute('aria-busy')};
 new MutationObserver(busy).observe(submit,{attributes:true,attributeFilter:['disabled']});
 requestAnimationFrame(()=>{if(dialog.open&&password?.isConnected&&
  (document.activeElement===dialog||document.activeElement===document.body||
   document.activeElement===dialog.querySelector('.verification-close')||!dialog.contains(document.activeElement)))password.focus()});
}
