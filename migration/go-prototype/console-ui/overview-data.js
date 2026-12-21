// Aggregates only complete, observed panel data. Counts across panels may overlap.
const count = n => Number.isSafeInteger(n) && n >= 0;
const sum = (rows, fn) => rows && rows.every(r => count(fn(r))) ? rows.reduce((n,r) => n + fn(r), 0) : null;
export function overviewData({panels, groups, overview, capacity}, scope = {}) {
 const catalog = Array.isArray(panels) ? panels : null;
 const groupRows = Array.isArray(groups?.groups) ? groups.groups : null;
 const selectedGroup = groupRows?.find(g => String(g.id) === String(scope.group));
 const members = scope.group ? (Array.isArray(selectedGroup?.panels) ? new Set(selectedGroup.panels.map(p=>String(p.id))) : null) : null;
 const validScope = !scope.group || members !== null;
 const selected = catalog && validScope ? catalog.filter(p => (!members || members.has(String(p.id))) && (!scope.panel || String(p.id) === String(scope.panel))) : null;
 const expected = selected && (!scope.panel || selected.length === 1) ? selected : null;
 const findRows = (items, key) => {
  if (!expected || !Array.isArray(items)) return null;
  const rows = expected.map(p => items.find(r => String(r[key]) === String(p.id)));
  return rows.every(Boolean) ? rows : null;
 };
 const observations = findRows(overview?.panels, 'id');
 const connected = observations && observations.every(p => p.status === 'connected') ? observations : null;
 const caps = findRows(capacity?.panels, 'panel_id');
 const fresh = caps && caps.every(c => c.fresh === true && [c.actual_clients,c.reserved_clients,c.max_panel_clients,c.effective_panel_maximum,c.available_clients].every(count)) ? caps : null;
 const inbounds = connected && connected.every(p=>Array.isArray(p.inbounds)) ? connected.flatMap(p=>p.inbounds) : null;
 const capInbounds = fresh && fresh.every(p=>Array.isArray(p.inbounds) && p.inbounds.every(i=>[i.max_clients,i.actual_clients,i.reserved_clients,i.available_clients].every(count))) ? fresh.flatMap(p=>p.inbounds) : null;
 const eligible = capInbounds?.filter(i=>i.eligible === true) ?? null;
 const enabledPanels = fresh && observations ? fresh.filter(c=>c.available_clients > 0 && expected.find(p=>String(p.id)===String(c.panel_id))?.enabled === true && observations?.some(p=>String(p.id)===String(c.panel_id)&&p.status==='connected')).length : null;
 return {selected:expected, observations, groups:groupRows, clients:sum(connected,p=>p.client_counts?.total),
  active:sum(connected,p=>p.client_counts?.active), expired:sum(connected,p=>p.client_counts?.expired),
  online:sum(connected,p=>p.online_clients), inboundTotal:inbounds?.length??null,
  inboundActive:inbounds && inbounds.every(i=>typeof i.enable==='boolean') ? inbounds.filter(i=>i.enable).length : null,
  inboundDisabled:inbounds && inbounds.every(i=>typeof i.enable==='boolean') ? inbounds.filter(i=>!i.enable).length : null,
  inboundFull:capInbounds && capInbounds.every(i=>typeof i.full==='boolean') ? capInbounds.filter(i=>i.full).length : null,
  panels:expected?.length??null, availablePanels:enabledPanels,
  panelLimit:sum(fresh,c=>c.max_panel_clients), panelEffectiveLimit:sum(fresh,c=>c.effective_panel_maximum), panelActual:sum(fresh,c=>c.actual_clients),
  panelReserved:sum(fresh,c=>c.reserved_clients), panelAvailable:sum(fresh,c=>c.available_clients),
  inboundLimit:sum(eligible,i=>i.max_clients), inboundActual:sum(eligible,i=>i.actual_clients),
  inboundReserved:sum(eligible,i=>i.reserved_clients), inboundAvailable:sum(eligible,i=>i.available_clients)};
}
