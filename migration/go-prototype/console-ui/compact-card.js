// Shared surfaces for dashboard, management and future Phase F modules.
import {element as el} from './components.js';
import {iconNode,featureIcons,actionIconName} from './icons.js';
import {button} from './buttons.js';
import {semanticTone} from './semantic-actions.js';

export function recordIcon(){
 const route=location.hash.slice(1).split('/')[0];
 return featureIcons[route]||'orders';
}
export function recordHeaderIcon(header,icon=recordIcon()){
 const mark=iconNode(icon);mark.classList.add('record-heading-icon');header.prepend(mark);return header;
}
const factIcons={'Server group':'groups','Plan':'layers','Validity':'clock','Code expiry':'clock',
 Customer:'customers','Customer ID':'clients','Record ID':'orders',Created:'clock',Wallet:'wallet',
 Panel:'panels',Inbound:'inbounds',Status:'check',Amount:'finance',Expiry:'clock',Devices:'clients',
 Quota:'storage',Price:'finance',Protocol:'network',Port:'inbounds',Online:'clients',
 Priority:'allocation',Reason:'templates',Change:'transactions','HCM status':'security'};
export function recordTiles(facts=[]){
 const grid=el('div','','record-tiles');
 for(const fact of facts){
  if(fact==null||fact==='')continue;
  const text=String(fact),split=text.indexOf(' · ');
  if(split<1){grid.append(el('p',text,'record-secondary'));continue}
  const label=text.slice(0,split),value=text.slice(split+3),tile=el('div','','record-tile'),copy=el('div','','record-tile-copy');
  tile.append(iconNode(factIcons[label]||'list'));copy.append(el('span',label),el('strong',value));tile.append(copy);grid.append(tile);
 }
 return grid;
}

// Move the existing guarded buttons out of a record menu. Their handlers,
// disabled state and accessible names are retained.
export function recordActionGrid(menu){
 const grid=el('div','','record-action-grid');
 const buttons=menu.querySelectorAll('.management-overflow-items > button');
 for(const button of buttons){
  const label=button.querySelector('.management-action-label');
  if(label){
   const full=label.textContent,short={'View details':'Details','Copy code':'Copy','Redemption history':'History'}[full]||full;
   label.textContent=short;button.setAttribute('aria-label',full);button.title=full;
  }
  grid.append(button);
 }
 return grid;
}
export function recordQuickAction(label,onClick,icon=actionIconName(label)){
 const b=button(label,{variant:'outline'});b.prepend(iconNode(icon));
 const tone=semanticTone(label);if(tone)b.dataset.actionTone=tone;
 b.onclick=onClick;return b;
}

export function cardSurface(node,{kind='record'}={}){
 node.classList.add('hc-card');node.dataset.cardKind=kind;return node;
}
export function cardHeader(node=el('div')){
 node.classList.add('hc-card-header');return node;
}
export function cardBody(node=el('div')){
 node.classList.add('hc-card-body');return node;
}
export function cardFooter(node=el('div')){
 node.classList.add('hc-card-footer');return node;
}
// Values are plain text or existing accessible elements. No HTML interpolation.
export function cardMetadata(items=[]){
 const row=el('div','','hc-card-meta');
 for(const item of items){
  const part=el('span','','hc-card-meta-item');
  if(item instanceof Node)part.append(item);else part.textContent=String(item);
  row.append(part);
 }
 return row;
}
export function cardStatus(text,state='neutral'){
 const badge=el('span',text,'hc-status');badge.dataset.state=state;return badge;
}

// Shared responsive metric layout. Pairs keep equal widths regardless of viewport.
export function CompactMetricGrid({layout='metrics',className='',tag='div'}={}){
 const grid=el(tag,'',`compact-metric-grid ${className}`.trim());
 grid.dataset.layout=layout;return grid;
}

/* Shared record hierarchy: title and status, primary value, secondary facts. */
export function CompactRecord({title,status=null,primary=null,facts=[],open=null}){
 const card=cardSurface(el('article','','compact-record'));
 const heading=recordHeaderIcon(cardHeader());
 const name=open?el('button',title,'compact-record-title'):el('strong',title,'compact-record-title');
 if(open){name.type='button';name.title=title;name.onclick=open}
 heading.append(name);if(status)heading.append(status);
 card.append(heading);
 if(primary)card.append(el('strong',primary,'compact-record-primary'));
 if(facts.length)card.append(recordTiles(facts));
 if(open){
  const actions=el('div','','record-action-grid');actions.append(recordQuickAction('Details',open,'eye'));card.append(actions);
  card.addEventListener('click',e=>{if(!e.target.closest('button,a,summary,details,input,select'))open()});
 }
 return card;
}
export function CompactFacts(facts){
 const list=el('div','','compact-facts');
 for(const fact of facts){if(fact==null||fact==='')continue;list.append(el('span',String(fact),'compact-fact'))}
 return list;
}

/* Recorded events only; callers provide verified timestamps and evidence. */
export function CompactTimeline(title){
 const section=el('section','','compact-timeline-section'),list=el('ol','','compact-timeline');
 section.append(el('h3',title),list);
 return {element:section,empty(message){section.append(el('p',message,'muted'))},
  add(title,facts=[],evidence=null){
   const item=el('li','','compact-timeline-item'),heading=el('strong',title);
   item.append(heading,cardMetadata(facts));if(evidence)item.append(el('p',evidence,'muted'));list.append(item);
  }};
}
