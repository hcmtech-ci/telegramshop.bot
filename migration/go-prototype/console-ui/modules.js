// Permission requirements mirror the corresponding backend routes.
export const groups=[
 ['', [['overview','Overview','', '◈']]],
 ['VPN Management',[['groups','Server Groups','panels','▦','/api/server-groups'],['panels','Panels','panels','▣'],['inbounds','Inbounds','panels','⇥'],['clients','Clients','keys','♙']]],
 ['Shop Management',[['customers','Customers','customers','♙'],['plans','Plans','plans','▤'],['orders','Orders','keys','▤'],['renewals','Renewals','renewals','↻'],['redeem','Free Keys & Redeem Codes','keys','◇']]],
 ['Finance',[['wallet','Wallet','wallet','▣'],['topups','Top-ups','payments','↑'],['transactions','Transactions','wallet','⇄'],['accounts','Payment Accounts','payments','▤']]],
 ['Operations',[['health','Server Health','monitoring','♥','/api/health'],['sync','Panel Synchronization','panels','↻','/api/sync/settings'],['transfers','Transfer Review','panels','⇄','/api/transfers/reviews'],['operations','Operations Center','customers','◈'],['allocation','Allocation History','panels','▦'],['notifications','Notifications','monitoring','♧']]],
 ['Communication',[['telegram','Telegram Bot','owner','➤'],['support','Support Inbox','customers','▣'],['templates','Message Templates','owner','▤']]],
 ['System',[['backup','Backup & Restore','owner','▣'],['admins','Admin Accounts','owner','♙'],['security','Security & Audit','security','◇'],['profile','My Profile','','♙'],['features','Feature Modules','owner','▦'],['settings','Settings','owner','⚙']]]
];
export const modules=groups.flatMap(([,items])=>items);
export function visibleModules(permissions){return modules.filter(([id, , permission])=>(!permission||permissions[permission]===true)&&(id!=='clients'||permissions.panels===true)&&(id!=='notifications'||['keys','renewals','customers','payments','wallet','panels','monitoring'].every(p=>permissions[p]===true)))}
export function visibleGroups(permissions){const ids=new Set(visibleModules(permissions).map(([id])=>id));return groups.map(([name,items])=>[name,items.filter(([id])=>ids.has(id))]).filter(([,items])=>items.length)}
