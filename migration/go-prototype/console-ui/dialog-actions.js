// Add a consistent action row to existing editable Admin dialogs.
export function setupDialogActions(){
 const enhance=form=>{
  if(!(form instanceof HTMLFormElement)||!form.matches('.vpn-form'))return;
  const dialog=form.closest('dialog.vpn-drawer:not(.vpn-filter-sheet):not(.free-renewal-dialog)');
  if(!dialog||form.querySelector('.admin-form-actions'))return;
  const submit=form.querySelector(':scope > button[type=submit]');
  const close=dialog.querySelector(':scope > button:last-child');
  if(!submit||!close||! /^(Save|Review and save|Save review|Review reply)$/i.test(submit.textContent.trim()))return;
  const row=document.createElement('div');row.className='admin-form-actions';
  const cancel=document.createElement('button');cancel.type='button';cancel.dataset.variant='secondary';cancel.textContent='Cancel';
  cancel.addEventListener('click',()=>close.click());
  row.append(cancel,submit);form.append(row);
 };
 const scan=node=>{if(!(node instanceof Element))return;enhance(node);node.querySelectorAll('form.vpn-form').forEach(enhance)};
 scan(document.body);
 new MutationObserver(records=>{for(const r of records)for(const n of r.addedNodes)scan(n)}).observe(document.body,{childList:true,subtree:true});
}