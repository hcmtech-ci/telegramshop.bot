export function element(tag,text='',className=''){
 const node=document.createElement(tag);node.textContent=text;node.className=className;return node;
}
export function confirmDialog(title,description){
 const dialog=document.getElementById('dialog');
 if(dialog.open)return Promise.resolve(false);
 document.getElementById('dialog-title').textContent=title;
 document.getElementById('dialog-body').textContent=description;
 dialog.returnValue='cancel';dialog.showModal();
 return new Promise(resolve=>dialog.addEventListener('close',()=>resolve(dialog.returnValue==='confirm'),{once:true}));
}
export function stateCard(state,message){
 const card=element('section','','card hc-card');card.dataset.cardKind='state';card.setAttribute('role',state==='error'?'alert':'status');
 card.append(element('h2',state),element('p',message,'muted'));return card;
}
export function dataTable(headers,rows){
 const wrap=element('div','','scroll'),table=element('table'),head=element('thead'),tr=element('tr');
 for(const h of headers){const th=element('th',h);th.scope='col';tr.append(th)}
 head.append(tr);table.append(head);const body=element('tbody');
 for(const row of rows){const line=element('tr');for(const value of row)line.append(element('td',String(value)));body.append(line)}
 table.append(body);wrap.append(table);return wrap;
}
