import {element as el} from './components.js';
import {button} from './buttons.js';
import {iconNode} from './icons.js';

export function resultMetric(label,value,icon,tone='blue'){
 const tile=el('div','','result-metric');tile.dataset.tone=tone;
 const text=el('span');text.append(el('small',label),el('strong',String(value??'Unavailable')));
 tile.append(iconNode(icon),text);return tile;
}

// The status response contains a scheme only. Full credentials are requested
// after verification and exist only for the duration of the action.
export function resultCredentials({load,verify,qr,allowed=true}){
 const section=el('section','','key-section result-credentials');
 section.append(el('h3','Connection credentials'));
 const feedback=el('p','','result-feedback');feedback.setAttribute('role','status');
 for(const [kind,label,short] of [['direct','VPN access key','key'],['subscription','Subscription link (SUB)','SUB']]){
  const row=el('div','','result-credential'),head=el('div','','result-credential-head');
  const state=el('small','Checking','key-availability');head.append(el('strong',label),state);
  const line=el('div','','result-credential-line'),preview=el('input');
  preview.readOnly=true;preview.value='••••••••';preview.setAttribute('aria-label',label+' masked preview');
  const copy=button('Copy '+short,{variant:'primary'}),show=button('Show QR',{variant:'outline'});
  copy.prepend(iconNode('copy'));show.prepend(iconNode('qr'));
  copy.disabled=show.disabled=true;
  let available=false,busy=false,timer;
  const action=async format=>{
   if(!available||busy)return;busy=true;copy.disabled=show.disabled=true;
   try{
    if(!await verify()||!row.isConnected)return;
    if(format==='qr'){await qr(kind,label,show);return}
    const data=await load(kind,'copy');
    if(typeof data?.value!=='string'||!data.value)throw Error();
    await navigator.clipboard.writeText(data.value);
    copy.replaceChildren(iconNode('check'),document.createTextNode('Copied'));copy.dataset.copied='true';feedback.textContent=label+' copied.';
    clearTimeout(timer);timer=setTimeout(()=>{copy.replaceChildren(iconNode('copy'),document.createTextNode('Copy '+short));delete copy.dataset.copied},1800);
   }catch{feedback.textContent='Could not copy or display '+label+'. Check access and browser permissions.'}
   finally{busy=false;copy.disabled=show.disabled=!available}
  };
  copy.onclick=()=>action('copy');show.onclick=()=>action('qr');
  line.append(preview,show,copy);row.append(head,line);section.append(row);
  const unavailable=()=>{available=false;state.textContent='Unavailable';state.dataset.available='false';preview.value='Not available';copy.disabled=show.disabled=true};
  if(!allowed)unavailable();
  else load(kind,'status').then(data=>{
   if(!data?.available){unavailable();return}
   available=true;state.textContent='Available';state.dataset.available='true';
   const safe=/^(vless|vmess|trojan|ss|https):\/\/…$/.test(data.preview||'');
   preview.value=safe?data.preview:'••••••••';copy.disabled=show.disabled=false;
  }).catch(unavailable);
 }
 section.append(feedback);return section;
}

export function resultQR(label,source,focus){
 const dialog=el('dialog','','key-qr-dialog'),img=el('img');
 img.alt=label+' QR code';img.src=source;
 const close=button('Close');close.onclick=()=>dialog.close();
 dialog.append(el('h2',label),img,close);document.body.append(dialog);
 dialog.addEventListener('close',()=>{img.removeAttribute('src');dialog.remove();focus?.focus()},{once:true});
 dialog.showModal();
}
