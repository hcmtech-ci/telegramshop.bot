import {element as el} from './components.js';
import {iconNode} from './icons.js';
import {cardSurface,cardHeader} from './compact-card.js';

// Shared settings navigation. Each row opens an authorized editor or detail view.
export function CompactSettingsList(groups){
 const grid=el('div','','compact-settings-grid');
 for(const group of groups){
  if(!group.items.length)continue;
  const section=cardSurface(el('section','','compact-settings-group'),{kind:'section'});
  section.append(cardHeader(el('h2',group.title)));
  const list=el('div','','compact-settings-rows');
  for(const item of group.items){
   const row=el('button','','compact-settings-row');row.type='button';
   const mark=el('span','','compact-settings-icon');mark.append(iconNode(item.icon||'settings'));
   const copy=el('span','','compact-settings-copy');copy.append(el('strong',item.label));
   if(item.value)copy.append(el('span',item.value,'muted'));
   const chevron=el('span','›','compact-settings-chevron');chevron.setAttribute('aria-hidden','true');
   row.append(mark,copy,chevron);row.onclick=item.open;list.append(row);
  }
  section.append(list);grid.append(section);
 }
 return grid;
}
