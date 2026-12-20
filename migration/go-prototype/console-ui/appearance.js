import {bindAction} from './buttons.js';
import {imagePreview} from './image-preview.js';

export function openDialog(dialog,trigger){
 if(dialog.open)return;
 dialog.addEventListener('close',()=>{if(trigger?.isConnected)trigger.focus()},{once:true});dialog.showModal();
}
export function setupAppearance(){
 const $=id=>document.getElementById(id),root=document.documentElement;
 let stored={};try{stored=JSON.parse(localStorage.getItem('console-appearance'))||{}}catch{}
 const bounded=(v,lo,hi,fallback)=>typeof v==='number'&&Number.isFinite(v)?Math.min(hi,Math.max(lo,v)):fallback;
 const defaults={enabled:false,glass:false,brightness:100,opacity:5,tint:8,transparency:3,watermark:true,watermarkOpacity:12};
 const p={enabled:stored.enabled===true,glass:stored.glass===true,brightness:bounded(stored.brightness,40,120,100),opacity:bounded(stored.opacity,0,30,5),tint:bounded(stored.tint,0,30,8),transparency:bounded(stored.transparency,0,12,3),watermark:stored.watermark!==false,watermarkOpacity:bounded(stored.watermarkOpacity,0,25,12)};
 let watermark='';try{const raw=localStorage.getItem('console-watermark')||'';if(/^data:image\/png;base64,[A-Za-z0-9+/=]+$/.test(raw)&&raw.length<3000000)watermark=raw}catch{}
 const fields={'grid-enabled':'enabled','grid-brightness':'brightness','grid-opacity':'opacity','grid-glass':'glass','card-tint':'tint','glass-opacity':'transparency','watermark-enabled':'watermark','watermark-opacity':'watermarkOpacity'};
 const ranges=[];
 for(const id of Object.keys(fields)){const input=$(id);if(input.type==='range'){
  const label=input.closest('label'),caption=document.createElement('span');caption.textContent=label.firstChild.textContent.trim();label.firstChild.replaceWith(caption);label.classList.add('appearance-range');
  const out=document.createElement('output');out.setAttribute('for',id);input.after(out);ranges.push([input,out])
 }}
 function showValues(){for(const [input,out] of ranges){out.value=input.value+'%';input.setAttribute('aria-valuetext',out.value)}}
 function apply(){
  root.dataset.grid=String(p.enabled);root.dataset.glass=String(p.glass);root.dataset.watermark=String(p.watermark);
  root.style.setProperty('--grid-alpha',String(p.opacity/100));root.style.setProperty('--grid-brightness',String(p.brightness/100));
  root.style.setProperty('--tint',p.tint+'%');root.style.setProperty('--glass-alpha',(100-p.transparency)+'%');
  root.style.setProperty('--watermark-opacity',String(p.watermarkOpacity/100));
  if(watermark)root.style.setProperty('--watermark-image','url("'+watermark+'")');else root.style.removeProperty('--watermark-image');showValues();
  $('watermark-status').textContent=watermark?'Image saved on this device.':'HCM theme wallpapers selected automatically.';
  $('watermark-remove').disabled=!watermark;
  try{localStorage.setItem('console-appearance',JSON.stringify(p))}catch{}
 }
 for(const [id,key] of Object.entries(fields)){const input=$(id);if(input.type==='checkbox')input.checked=p[key];else input.value=p[key];input.oninput=()=>{p[key]=input.type==='checkbox'?input.checked:Number(input.value);apply()}}
 const watermarkInput=$('watermark-file'),watermarkLabel=watermarkInput.closest('label');
 const scheme=matchMedia('(prefers-color-scheme: dark)');
 const defaultImage=()=>((root.dataset.theme==='dark'||(root.dataset.theme!=='light'&&scheme.matches))?'hcm-graphite-desktop.jpg':'hcm-pearl-desktop.jpg');
 const watermarkPicker=imagePreview(watermarkInput,{current:watermark||defaultImage(),limits:'PNG, JPEG or WebP · Maximum 2 MB',fallback:'Default',shape:'image'});
 const syncDefault=()=>{if(!watermark)watermarkPicker.setCurrent(defaultImage())};
 $('theme').addEventListener('change',syncDefault);scheme.addEventListener('change',syncDefault);
 $('appearance-close').onclick=()=>$('appearance').close();
 const watermarkField=document.createElement('div');watermarkField.className='watermark-picker-field';
 const watermarkTitle=document.createElement('span');watermarkTitle.textContent='Watermark image';
 watermarkField.append(watermarkTitle,watermarkPicker);watermarkLabel.replaceWith(watermarkField);
 $('watermark-file').onchange=async e=>{
  const file=e.target.files?.[0];if(!file)return;
  try{
   if(!['image/png','image/jpeg','image/webp'].includes(file.type)||file.size>2*1024*1024)throw Error();
   const bitmap=await createImageBitmap(file);if(bitmap.width*bitmap.height>16000000){bitmap.close();throw Error()}
   const scale=Math.min(1,1200/Math.max(bitmap.width,bitmap.height)),canvas=document.createElement('canvas');canvas.width=Math.max(1,Math.round(bitmap.width*scale));canvas.height=Math.max(1,Math.round(bitmap.height*scale));canvas.getContext('2d').drawImage(bitmap,0,0,canvas.width,canvas.height);bitmap.close();
   const data=canvas.toDataURL('image/png');if(data.length>=3000000)throw Error();localStorage.setItem('console-watermark',data);watermark=data;watermarkPicker.setCurrent(data,file.name);p.watermark=true;$('watermark-enabled').checked=true;apply();
  }catch{watermarkPicker.setCurrent(watermark||defaultImage());$('watermark-status').textContent='Image could not be saved. Use a smaller PNG, JPEG or WebP image.'}finally{e.target.value=''}
 };
 bindAction($('watermark-remove'),()=>{localStorage.removeItem('console-watermark');watermark='';watermarkPicker.setCurrent(defaultImage());p.watermark=false;$('watermark-enabled').checked=false;apply()},{sensitive:true,confirmation:{title:'Remove watermark?',description:'Remove the image saved on this device?'}});
 $('appearance-reset').onclick=()=>{
  Object.assign(p,defaults);for(const [id,key] of Object.entries(fields)){const input=$(id);if(input.type==='checkbox')input.checked=p[key];else input.value=p[key]}
  $('theme').value='system';$('theme').dispatchEvent(new Event('change'));$('density').value='compact';$('density').dispatchEvent(new Event('change'));apply();
 };
 apply();
 $('appearance-open').onclick=()=>{const profile=$('profile');profile.open=false;openDialog($('appearance'),profile.querySelector('summary'))};
}
