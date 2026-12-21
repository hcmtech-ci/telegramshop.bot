const paths={
 monitor:'M3 4h18v13H3z M8 21h8 M12 17v4',
 information:'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M12 11v5 M12 8h.01',
 warning:'M12 3l10 18H2z M12 9v5 M12 17h.01',
 stop:'M8 3h8l5 5v8l-5 5H8l-5-5V8z',
 trash:'M4 7h16 M9 7V4h6v3 M6 7l1 14h10l1-14 M10 10v8 M14 10v8',
 eye:'M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12z M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z',
 eyeOff:'M3 3l18 18 M9 5.5A13 13 0 0 1 12 5c6 0 10 7 10 7a17 17 0 0 1-4 4 M6 7a20 20 0 0 0-4 5s4 7 10 7c2 0 3-.4 5-1',
 vpnGroup:'M12 3l8 4v5c0 5-4 8-8 10-4-2-8-5-8-10V7z M8 12h8 M12 8v8',
 shopGroup:'M3 9l2-5h14l2 5 M4 9v12h16V9 M3 9h18 M9 21v-7h6v7',
 financeGroup:'M4 7l8-4 8 4v2H4z M6 10v8 M10 10v8 M14 10v8 M18 10v8 M3 21h18 M4 18h16',
 opsGroup:'M3 12h4l3-8 4 16 3-8h4',
 commGroup:'M4 4h16v13H9l-5 4z M8 9h8 M8 13h5',
 systemGroup:'M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8z M10 2h4l1 3 3 1 3-1 2 4-2 3 2 3-2 4-3-1-3 1-1 3h-4l-1-3-3-1-3 1-2-4 2-3-2-3 2-4 3 1 3-1z',
 save:'M4 3h13l4 4v14H4z M8 3v7h9V3 M8 21v-8h9v8',
 copy:'M8 8h13v13H8z M16 8V3H3v13h5',
 qr:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h3v3h-3z M18 18h3v3h-3z',
 permissions:'M12 3l8 4v5c0 5-4 8-8 10-4-2-8-5-8-10V7z M9 12l2 2 4-5',
 check:'M4 12l5 5L20 6',
 revoke:'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M6 18L18 6',
 reset:'M4 10a8 8 0 1 1 2 8 M4 4v6h6',
 orders:'M5 3h14v18l-3-2-4 2-4-2-3 2z M8 8h8 M8 12h8',
 wallet:'M4 7l13-4v4 M4 7h16v13H4z M15 12h6v4h-6z',
 topups:'M4 8h16v12H4z M12 5v9 M8 9l4-4 4 4',
 transactions:'M3 8h16 M15 4l4 4-4 4 M21 16H5 M9 12l-4 4 4 4',
 accounts:'M3 7h18v12H3z M3 10h18 M6 15h5',
 redeem:'M3 9h18v4H3z M5 13v8h14v-8 M12 9v12 M12 9c-8 0-8-6-4-6 3 0 4 6 4 6z M12 9c8 0 8-6 4-6-3 0-4 6-4 6z',
 transfers:'M4 7h13l-3-3 M17 7l-3 3 M20 17H7l3-3 M7 17l3 3',
 sync:'M20 8a8 8 0 0 0-14-2L3 9 M3 4v5h5 M4 16a8 8 0 0 0 14 2l3-3 M21 20v-5h-5 M9 12h6',
 allocation:'M12 4v5 M5 16v-5h14v5 M9 2h6v3H9z M2 16h6v5H2z M16 16h6v5h-6z',
 notifications:'M18 9a6 6 0 0 0-12 0c0 5-3 6-3 8h18c0-2-3-3-3-8 M9 20h6',
 templates:'M5 3h11l3 3v15H5z M15 3v5h4 M8 12h8 M8 16h6',
 profile:'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M5 21v-2c0-4 3-6 7-6s7 2 7 6v2',
 admins:'M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M2 20c0-5 3-7 7-7 M17 12l5 2v3c0 2-2 4-5 5-3-1-5-3-5-5v-3z',
 features:'M3 4h8v7H3z M14 4h7v7h-7z M3 14h8v7H3z M17 14v7 M14 17h7',
 support:'M4 13v-2a8 8 0 0 1 16 0v2 M4 12h3v6H4z M17 12h3v6h-3z M20 17c0 4-3 5-7 5',
 history:'M4 9a9 9 0 1 1 0 7 M2 4v6h6 M12 7v5l4 2',
 image:'M3 4h18v16H3z M7 9a2 2 0 1 0 4 0 2 2 0 0 0-4 0z M4 17l5-5 4 4 3-4 5 5',
 lock:'M6 10h12v11H6z M8 10V7a4 4 0 0 1 8 0v3 M12 14v3',
 logout:"M10 4H4v16h6 M14 8l5 4-5 4 M8 12h11",
 edit:"M4 20l4-1 12-12-3-3L5 16z M15 6l3 3",
 download:"M12 3v12 M7 10l5 5 5-5 M4 17v4h16v-4",
 upload:"M12 16V4 M7 9l5-5 5 5 M4 17v4h16v-4",
 layers:'M12 3l9 5-9 5-9-5 9-5z M3 12l9 5 9-5 M3 16l9 5 9-5',
 circle:'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z',
 cpu:'M6 6h12v12H6z M9 9h6v6H9z M9 3v3 M15 3v3 M9 18v3 M15 18v3 M3 9h3 M3 15h3 M18 9h3 M18 15h3',
 ram:'M3 6h18v10H3z M6 16v3 M10 16v3 M14 16v3 M18 16v3 M7 9v4 M12 9v4 M17 9v4',
 storage:'M4 6c0-3 16-3 16 0v12c0 3-16 3-16 0z M4 6c0 3 16 3 16 0 M4 12c0 3 16 3 16 0',
 network:'M3 8h16 M15 4l4 4-4 4 M21 16H5 M9 12l-4 4 4 4',
 key:'M14 10a5 5 0 1 0-4 4l-7 7h4l2-2h2v-2l3-3 M16 8h1',
 clock:'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18z M12 7v5l4 2',
 telegram:'M3 11l18-8-4 18-6-6-4 3 1-6 10-6-12 5z',
 cards:'M3 3h8v8H3z M14 3h7v8h-7z M3 14h8v7H3z M14 14h7v7h-7z',
 list:'M8 5h13 M8 12h13 M8 19h13 M3 5h1 M3 12h1 M3 19h1',
 more:'M5 12h1 M11 12h1 M17 12h1',
 add:'M12 4v16 M4 12h16',
 menu:'M3 6h18 M3 12h18 M3 18h18',
 close:'M5 5l14 14 M19 5L5 19',
 search:'M10 17a7 7 0 1 0 0-14 7 7 0 0 0 0 14z M15 15l6 6',
 filter:'M3 5h18l-7 8v6l-4-2v-4z',
 refresh:'M20 8a8 8 0 0 0-14-2L3 9 M3 4v5h5 M4 16a8 8 0 0 0 14 2l3-3 M21 20v-5h-5',
 appearance:'M12 3a9 9 0 1 0 0 18V3z M12 3a9 9 0 0 1 0 18',
 overview:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
 groups:'M3 7h7l2 2h9v11H3z M3 7V4h7l2 3h8v2',
 panels:'M3 4h18v6H3z M3 14h18v6H3z M6 7h1 M6 17h1',
 inbounds:'M3 12h13 M12 8l4 4-4 4 M19 5h2v14h-2',
 clients:'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M4 21c0-5 3-7 8-7s8 2 8 7',
 customers:'M9 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M2 21c0-5 3-7 7-7 M16 5a4 4 0 0 1 0 8 M15 15c4 0 7 2 7 6',
 plans:'M4 4h16v16H4z M8 8h8 M8 12h8 M8 16h5',
 finance:'M3 7h18v12H3z M3 7V5h14 M15 12h6v4h-6z',
 renewals:'M20 8a8 8 0 1 0 1 7 M20 3v5h-5',
 operations:'M12 3l8 4v5c0 5-4 8-8 10-4-2-8-5-8-10V7z M8 12h3l2-4 2 7 2-3',
 monitoring:'M3 12h4l2-6 4 12 3-8 2 2h3',
 backup:'M4 7h16v12H4z M3 4h18v3H3z M9 12h6',
 shield:'M12 3l8 4v5c0 5-4 8-8 10-4-2-8-5-8-10V7z',
 security:'M12 3l8 4v5c0 5-4 8-8 10-4-2-8-5-8-10V7z M9 12l2 2 4-5',
 settings:'M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8z M12 2v3 M12 19v3 M2 12h3 M19 12h3 M5 5l2 2 M17 17l2 2 M19 5l-2 2 M7 17l-2 2'
};
export const featureIcons={
 overview:'overview',groups:'groups',panels:'panels',inbounds:'inbounds',clients:'clients',
 customers:'customers',plans:'plans',orders:'orders',renewals:'renewals',redeem:'redeem',
 wallet:'wallet',topups:'topups',transactions:'transactions',accounts:'accounts',
 health:'monitoring',sync:'sync',transfers:'transfers',operations:'operations',
 allocation:'allocation',notifications:'notifications',telegram:'telegram',support:'support',
 templates:'templates',backup:'backup',admins:'admins',security:'security',profile:'profile',
 features:'features',settings:'settings'
};
export const groupIcons={'VPN Management':'vpnGroup','Shop Management':'shopGroup',Finance:'financeGroup',Operations:'opsGroup',Communication:'commGroup',System:'systemGroup'};
export function iconNode(name){
 const ns='http://www.w3.org/2000/svg',svg=document.createElementNS(ns,'svg'),path=document.createElementNS(ns,'path');
 svg.setAttribute('viewBox','0 0 24 24');svg.setAttribute('aria-hidden','true');svg.setAttribute('class','ui-icon');svg.dataset.icon=name;path.setAttribute('d',paths[name]||paths.settings);svg.append(path);return svg;
}

// Shared action labels used by record menus.
export function actionIconName(label){
 const text=String(label||'').trim().toLowerCase();
 if(/history|audit|activity/.test(text))return 'history';
 if(/^(view|details|show details|preview)\b/.test(text))return 'eye';
 if(/^edit\b/.test(text))return 'edit';
 if(/^delete\b/.test(text))return 'trash';
 if(/^copy\b/.test(text))return 'copy';
 if(/^disable\b|^revoke\b|^reject\b/.test(text))return 'revoke';
 if(/^enable\b|^resume\b|^approve\b/.test(text))return 'check';
 if(/^pause\b|^reset\b/.test(text))return 'reset';
 if(/credential|key\b/.test(text))return 'key';
 if(/^manage\b/.test(text))return 'settings';
 if(/^test\b|^retry\b|^refresh\b/.test(text))return 'refresh';
 if(/^add\b|^create\b/.test(text))return 'add';
 if(/^permissions\b/.test(text))return 'permissions';
 return 'list';
}

// Add action marks to existing text buttons without changing their handlers.
export function setupActionIcons(){
 const actions={'close':'close','cancel':'close','save':'save','refresh':'refresh',
  'done':'check','confirm':'check','apply':'check','verify':'security','sign in':'lock',
  'add':'add','create':'add','enable':'check','approve':'check','credit':'topups',
  'preview':'eye','view':'eye','details':'list','reset':'reset','replace':'refresh',
  'retry':'refresh','warning':'operations','delete':'trash','reject':'close',
  'disable':'revoke','revoke':'revoke','debit':'wallet','back':'inbounds',
  'unlimited':'layers','custom':'settings',
  'edit':'edit','permissions':'permissions','telegram link':'telegram','copy':'copy','copy code':'copy',
  'copy key':'copy','show qr':'qr','qr':'qr','search':'search','filters':'filter',
  'review reply':'support','open conversation':'support','mark read':'check',
  'reset to default':'reset','remove image':'revoke','choose image':'image',
  'sign out':'logout','appearance':'appearance','my profile':'profile',
  'account security':'security','create admin':'add','add panel':'add','issue key':'key'};
 const enhance=b=>{
  if(!(b instanceof HTMLButtonElement)||b.matches('[data-action-icon],.image-picker-choose,.floating-password-toggle')||
     b.querySelector('svg,.button-icon,.management-icon')||b.getAttribute('aria-label'))return;
  const name=actions[b.textContent.trim().toLowerCase()];if(!name)return;
  b.dataset.actionIcon=name;b.prepend(iconNode(name));
 };
 const scan=n=>{if(!(n instanceof Element))return;enhance(n);n.querySelectorAll('button').forEach(enhance)};
 scan(document.body);
 new MutationObserver(records=>{for(const r of records)for(const n of r.addedNodes)scan(n)}).observe(document.body,{childList:true,subtree:true});
}
