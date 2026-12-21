import test from 'node:test';
import assert from 'node:assert/strict';
import {panelOverviewData,freshPanelCapacity} from './console-ui/panel-overview-data.js';
const panel={id:1,status:'connected',client_counts:{total:7},online_clients:2,inbounds:[{id:13,up:10,down:20},{id:14,up:0,down:5}]};
test('selected panel only, distinct client counts and traffic',()=>{
 const r=panelOverviewData(1,{overview:{panels:[panel,{...panel,id:2}]},capacity:{panel_id:1,fresh:true},health:{Panel:1}});
 assert.equal(r.clients,7);assert.equal(r.online,2);assert.equal(r.inboundCount,2);
 assert.equal(r.upload,10);assert.equal(r.download,25);assert.equal(r.health.Panel,1);
});
test('cross-panel evidence and ambiguous rows rejected',()=>{
 const r=panelOverviewData(2,{overview:{panels:[panel]},capacity:{panel_id:1},health:{Panel:1}});
 assert.equal(r.panel,null);assert.equal(r.capacity,null);assert.equal(r.health,null);assert.equal(r.clients,null);
 assert.equal(panelOverviewData(1,{overview:{panels:[panel,panel]}}).panel,null);
});
test('disconnected or incomplete observations do not become zero',()=>{
 const r=panelOverviewData(1,{overview:{panels:[{...panel,status:'unavailable'}]}});
 assert.equal(r.inboundCount,null);assert.equal(r.online,null);assert.equal(r.upload,null);
 const partial=panelOverviewData(1,{overview:{panels:[{...panel,inbounds:[{id:13,up:0}]}]}});
 assert.equal(partial.upload,0);assert.equal(partial.download,null);
});

test('capacity expires at the allocator freshness boundary',()=>{
 const now=Date.now(),cap={fresh:true,last_successful_sync:new Date(now).toISOString()};
 assert.equal(freshPanelCapacity(cap,now+15000),true);
 assert.equal(freshPanelCapacity(cap,now+15001),false);
 assert.equal(freshPanelCapacity({...cap,fresh:false},now),false);
 assert.equal(freshPanelCapacity({fresh:true},now),false);
 assert.equal(freshPanelCapacity(cap,now-2000),false);
});

import {trafficSummary} from './console-ui/panel-overview-data.js';
test('traffic summary uses panel-direction counters and never invents host totals',()=>{
 const rows=trafficSummary(1,{panels:[panel]});
 assert.deepEqual(rows[0],{source:'VPN',received:10,sent:25,total:35});
 assert.deepEqual(rows[1],{source:'Host',received:null,sent:null,total:null});
 assert.equal(trafficSummary(2,{panels:[panel]})[0].total,null);
 const partial=trafficSummary(1,{panels:[{...panel,inbounds:[{id:13,up:0}]}]});
 assert.equal(partial[0].received,0);assert.equal(partial[0].sent,null);assert.equal(partial[0].total,null);
});

import {formatTrafficBytes} from './console-ui/panel-overview-data.js';
import {visibleGroups} from './console-ui/modules.js';
test('traffic totals retain fractional precision and distinguish unavailable from zero',()=>{
 assert.equal(formatTrafficBytes(1105954079,'en-US'),'1.03 GiB');
 assert.equal(formatTrafficBytes(1024,'en-US'),'1 KiB');
 assert.equal(formatTrafficBytes(0,'en-US'),'0 B');
 for(const n of [null,undefined,-1,NaN,Number.MAX_SAFE_INTEGER+1])assert.equal(formatTrafficBytes(n,'en-US'),'Unavailable');
});
test('navigation retains all management groups and respects revoked permissions',()=>{
 const permissions=Object.fromEntries(['panels','keys','customers','plans','renewals','wallet','payments','monitoring','owner','security'].map(p=>[p,true]));
 const groups=visibleGroups(permissions),ids=groups.flatMap(([,items])=>items.map(([id])=>id));
 for(const id of ['overview','groups','panels','inbounds','clients','customers','plans','orders','renewals','redeem','wallet','topups','transactions','accounts','health','sync','transfers','operations','allocation','notifications','telegram','support','templates','backup','admins','security','profile','features','settings'])assert.ok(ids.includes(id),id);
 const revoked=visibleGroups({...permissions,panels:false,keys:false}).flatMap(([,items])=>items.map(([id])=>id));
 assert.ok(revoked.includes('overview'));assert.ok(!revoked.includes('panels'));assert.ok(!revoked.includes('clients'));
});
