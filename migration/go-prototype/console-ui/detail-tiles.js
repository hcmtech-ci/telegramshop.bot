import {element as el} from './components.js';
export function detailTile(label,value,{tone='',wide=false}={}){
 const tile=el('div','','detail-tile'+(wide?' detail-tile-wide':''));
 if(tone)tile.dataset.tone=tone;
 tile.append(el('span',label,'detail-label'),el('strong',String(value??'Unavailable'),'detail-value'));return tile;
}
export function detailGrid(){return el('div','','detail-tile-grid')}
export function financialTone(value){
 try{const n=BigInt(String(value));return n>0n?'positive':n<0n?'negative':'neutral'}catch{return 'neutral'}
}
export function signedMoney(value,format){
 const text=format(value);if(text==='Unavailable')return text;
 try{return BigInt(String(value))>0n?'+'+text:text}catch{return text}
}
