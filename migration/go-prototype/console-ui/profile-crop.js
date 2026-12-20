import {iconNode} from './icons.js';

// Changes remain local until the profile form is saved.
export function profileCrop({current='',remove}={}){
 const make=(tag,text='')=>{const n=document.createElement(tag);n.textContent=text;return n};
 const root=make('div');root.className='profile-crop';
 const preview=make('canvas');preview.width=preview.height=512;preview.className='profile-crop-preview';preview.setAttribute('aria-label','Profile picture preview');
 const info=make('div'),title=make('strong','Profile picture'),input=make('input');input.type='file';input.accept='image/png,image/jpeg,image/webp';input.hidden=true;
 const btn=(text,icon,fn)=>{const b=make('button');b.type='button';if(icon)b.append(iconNode(icon));b.append(text);b.onclick=fn;return b};
 const choose=btn('Choose image','image',()=>input.click());
 const hint=make('small','PNG, JPEG or WebP · Maximum 10 MB'),name=make('span'),status=make('p');status.setAttribute('role','status');
 let image=null,selected=null,angle=0,zoom=1,x=0,y=0,generation=0,invalid=false,loading=false,edited=false,crop=null;
 function paint(canvas){
  const c=canvas.getContext('2d');c.clearRect(0,0,512,512);
  if(remove?.checked||!image){c.fillStyle='#075d65';c.fillRect(0,0,512,512);c.fillStyle='#fff';c.font='bold 130px system-ui';c.textAlign='center';c.textBaseline='middle';c.fillText('HCM',256,256);return}
  c.save();c.translate(256+x,256+y);c.rotate(angle*Math.PI/180);
  const scale=512/Math.min(image.width,image.height)*zoom;
  c.drawImage(image,-image.width*scale/2,-image.height*scale/2,image.width*scale,image.height*scale);c.restore();
 }
 function draw(){paint(preview);if(crop)paint(crop.canvas)}
 function constrain(){
  if(image){const scale=512/Math.min(image.width,image.height)*zoom,swap=angle%180!==0;
   const mx=Math.max(0,((swap?image.height:image.width)*scale-512)/2),my=Math.max(0,((swap?image.width:image.height)*scale-512)/2);
   x=Math.max(-mx,Math.min(mx,x));y=Math.max(-my,Math.min(my,y))}
  draw();
 }
 const cropButton=btn('Crop image','image',openCrop);
 const removeButton=btn('Remove picture','trash',()=>{if(!remove)return;remove.checked=!remove.checked;remove.dispatchEvent(new Event('change'))});
 removeButton.dataset.semantic='delete';removeButton.className='profile-remove-action';
 function updateButtons(){cropButton.disabled=!image||!!remove?.checked||loading;removeButton.disabled=!current&&!selected;removeButton.textContent=remove?.checked?'Undo removal':'Remove picture';removeButton.prepend(iconNode('trash'))}
 function openCrop(){
  if(!image||remove?.checked||crop)return;
  const before={angle,zoom,x,y,edited};
  const d=make('dialog');d.className='release-dialog profile-crop-dialog';
  const head=make('div');head.className='release-heading';const h=make('h2','Crop profile picture');h.id='profile-crop-title';d.setAttribute('aria-labelledby',h.id);
  const close=btn('','close',()=>d.close());close.setAttribute('aria-label','Close crop dialog');head.append(h,close);
  const body=make('div');body.className='release-body crop-dialog-body';
  const canvas=make('canvas');canvas.width=canvas.height=512;canvas.className='profile-crop-preview';canvas.tabIndex=0;canvas.setAttribute('aria-label','Crop preview. Use arrow keys to move.');
  const range=make('input');range.type='range';range.min='1';range.max='3';range.step='.05';range.value=String(zoom);
  const label=make('label','Zoom '),percent=make('strong',Math.round(zoom*100)+'%');label.append(percent,range);
  const tools=make('div');tools.className='profile-crop-tools';
  tools.append(btn('Rotate','reset',()=>{angle=(angle+90)%360;constrain()}),btn('Reset crop','reset',()=>{angle=x=y=0;zoom=1;range.value='1';percent.textContent='100%';constrain()}));
  range.oninput=()=>{zoom=Number(range.value);percent.textContent=Math.round(zoom*100)+'%';constrain()};
  let drag=null;canvas.onpointerdown=e=>{drag=[e.clientX,e.clientY];canvas.setPointerCapture(e.pointerId)};
  canvas.onpointermove=e=>{if(!drag)return;const k=512/canvas.getBoundingClientRect().width;x+=(e.clientX-drag[0])*k;y+=(e.clientY-drag[1])*k;drag=[e.clientX,e.clientY];constrain()};
  canvas.onpointerup=canvas.onpointercancel=()=>drag=null;
  canvas.onkeydown=e=>{const delta={ArrowLeft:[-8,0],ArrowRight:[8,0],ArrowUp:[0,-8],ArrowDown:[0,8]}[e.key];if(delta){e.preventDefault();x+=delta[0];y+=delta[1];constrain()}};
  body.append(canvas,label,tools);
  const foot=make('div');foot.className='release-footer';let applied=false;
  foot.append(btn('Cancel','close',()=>d.close()),btn('Apply crop','check',()=>{applied=true;edited=true;d.close()}));
  d.append(head,body,foot);document.body.append(d);crop={canvas};draw();
  d.addEventListener('close',()=>{crop=null;if(!applied)({angle,zoom,x,y,edited}=before);draw();d.remove();cropButton.focus()},{once:true});d.showModal();
 }
 info.append(title,choose,hint,name,cropButton,removeButton,status,input);root.append(preview,info);
 draw();updateButtons();
 if(current){const img=new Image();img.onload=()=>{if(!selected&&!remove?.checked&&generation===0){image=img;draw();updateButtons()}};img.src=current}
 input.onchange=()=>{
  const file=input.files[0];if(!file)return;
  const ticket=++generation;invalid=true;loading=false;updateButtons();
  if(file.size>10*1024*1024||!['image/png','image/jpeg','image/webp'].includes(file.type)){input.value='';status.textContent='Choose a PNG, JPEG or WebP image up to 10 MB.';return}
  loading=true;status.textContent='Loading preview…';const reader=new FileReader();
  const fail=msg=>{if(ticket===generation){loading=false;input.value='';status.textContent=msg;updateButtons()}};
  reader.onerror=()=>fail('Unable to read image.');
  reader.onload=()=>{const img=new Image();img.onerror=()=>fail('Invalid image.');
   img.onload=()=>{if(ticket!==generation)return;
    if(img.width>4096||img.height>4096||img.width*img.height>16000000){fail('Image dimensions exceed the limit.');return}
    loading=false;selected=file;image=img;angle=x=y=0;zoom=1;edited=false;invalid=false;if(remove)remove.checked=false;
    name.textContent=file.name;status.textContent='Preview ready';draw();updateButtons()};
   img.src=String(reader.result)};reader.readAsDataURL(file);
 };
 remove?.addEventListener('change',()=>{
  if(remove.checked){generation++;loading=invalid=false;selected=null;input.value='';name.textContent='';status.textContent='Picture will be removed on save.';draw()}
  else if(current&&!selected){const img=new Image();img.onload=()=>{if(!remove.checked&&!selected){image=img;draw();updateButtons()}};img.src=current}
  else draw();updateButtons();
 });
 root.exportImage=()=>new Promise((resolve,reject)=>{
  if(invalid||loading)return reject(Error('Choose a valid image first'));
  if(!selected&&!edited)return resolve(null);
  preview.toBlob(blob=>blob?resolve(blob):reject(Error('Image optimization failed')),'image/png');
 });
 return root;
}
