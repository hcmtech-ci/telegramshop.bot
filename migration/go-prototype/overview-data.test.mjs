import test from 'node:test';
import assert from 'node:assert/strict';
import {overviewData} from './console-ui/overview-data.js';
function fixture(){
 return {
  panels:[{id:1,enabled:true},{id:2,enabled:true}],
  groups:{groups:[{id:5,panels:[{id:1}]},{id:6,panels:[{id:2}]}]},
  overview:{panels:[{id:1,status:'connected',client_counts:{total:7,active:5,expired:1},online_clients:2,inbounds:[{enable:true},{enable:false}]},{id:2,status:'connected',client_counts:{total:3,active:2,expired:0},online_clients:1,inbounds:[{enable:true}]}]},
  capacity:{panels:[{panel_id:1,fresh:true,actual_clients:7,reserved_clients:1,max_panel_clients:85,effective_panel_maximum:8,available_clients:0,inbounds:[{eligible:true,max_clients:8,actual_clients:7,reserved_clients:1,available_clients:0,full:true},{eligible:false,max_clients:8,actual_clients:0,reserved_clients:0,available_clients:8,full:false}]},{panel_id:2,fresh:true,actual_clients:3,reserved_clients:0,max_panel_clients:85,effective_panel_maximum:8,available_clients:5,inbounds:[{eligible:true,max_clients:8,actual_clients:3,reserved_clients:0,available_clients:5,full:false}]}]}
 };
}
test('scoped counts distinguish clients, online and reservations',()=>{
 const f=fixture(),all=overviewData(f),group=overviewData(f,{group:'5'}),panel=overviewData(f,{panel:'2'});
 assert.deepEqual([all.clients,all.online,all.active,all.expired,all.inboundTotal,all.inboundActive,all.inboundDisabled,all.inboundFull],[10,3,7,1,3,2,1,1]);
 assert.deepEqual([group.clients,group.panelActual,group.panelReserved,group.inboundLimit,group.inboundReserved,group.availablePanels],[7,7,1,8,1,0]);
 assert.deepEqual([panel.clients,panel.panelAvailable,panel.inboundAvailable],[3,5,5]);
});
test('missing, stale, and unknown evidence stays unavailable',()=>{
 const f=fixture();f.capacity.panels[0].fresh=false;f.overview.panels[0].status='unavailable';
 const d=overviewData(f);assert.equal(d.clients,null);assert.equal(d.panelActual,null);assert.equal(d.inboundFull,null);
 assert.equal(overviewData(f,{group:'999'}).clients,null);
 assert.equal(overviewData({...f,overview:null}).availablePanels,null);
});
test('zero is distinct from unknown and no implicit group switch',()=>{
 const f=fixture();f.groups.groups.push({id:7,panels:[]});
 assert.equal(overviewData(f,{group:'7'}).clients,0);
 assert.equal(overviewData(f,{group:'99'}).clients,null);
 f.capacity.panels.pop();assert.equal(overviewData(f).panelAvailable,null);
});
