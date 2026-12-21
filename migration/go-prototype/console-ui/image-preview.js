import {iconNode} from './icons.js';
// Local previews never persist files or change the original upload control.
export function imagePreview(input,{current='',fallback='HCM',limits='',shape='image',remove=null,title=''}={}){
 const root=document.createElement('div');root.className='image-picker image-picker-'+shape;
 const preview=document.createElement('div');preview.className='image-picker-preview';
 const info=document.createElement('div');info.className='image-picker-info';
 const choose=document.createElement('button');choose.type='button';choose.className='image-picker-choose';choose.append(iconNode('image'),document.createTextNode('Choose image'));
 const filename=document.createElement('span');filename.className='image-picker-name';filename.setAttribute('aria-live','polite');
 const hint=document.createElement('small');hint.className='muted';hint.textContent=limits;
 input.classList.add('image-picker-input');input.tabIndex=-1;
 let url='',savedName='';
 const release=()=>{if(url){URL.revokeObjectURL(url);url=''}};
 const render=()=>{
  release();preview.replaceChildren();filename.textContent=input.files?.[0]?.name||savedName;
  const file=input.files?.[0];
  if(remove?.checked){preview.textContent=fallback;filename.textContent='Default image'}
  else if(file||current){const img=document.createElement('img');img.alt='';img.src=file?(url=URL.createObjectURL(file)):current;img.onerror=()=>{preview.textContent=fallback};preview.append(img)}
  else preview.textContent=fallback;
 };
 choose.onclick=()=>input.click();
 input.addEventListener('change',()=>{if(input.files?.length&&remove)remove.checked=false;render()});
 remove?.addEventListener('change',()=>{if(remove.checked)input.value='';render()});
 const observer=new MutationObserver(()=>{if(!root.isConnected){release();observer.disconnect()}});
 root.append(preview,info,input);
 if(title){const heading=document.createElement('strong');heading.className='image-picker-title';heading.textContent=title;info.append(heading)}
 info.append(choose,hint,filename);
 // The caller inserts the root synchronously into the dialog.
 queueMicrotask(()=>{if(root.isConnected)observer.observe(document.body,{childList:true,subtree:true});else release()});
 root.setCurrent=(value,name='')=>{current=value||'';savedName=name;input.value='';render()};
 render();return root;
}
