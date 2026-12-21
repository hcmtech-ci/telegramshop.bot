import test from 'node:test';
import assert from 'node:assert/strict';
import {hostCounterLabel} from './console-ui/monitor-series.js';

test('host counters retain full precision and identify scope',()=>{
 const label=hostCounterLabel({rx_bytes:'18446744073709551615',tx_bytes:'0',scope:'interface'});
 assert.ok(label.includes(new Intl.NumberFormat().format(18446744073709551615n)));
 assert.match(label,/selected interface/);
 assert.match(hostCounterLabel({rx_bytes:'1',tx_bytes:'2',scope:'all-non-loopback'}),/all non-loopback/);
});
test('unavailable and invalid counters remain unavailable',()=>{
 for(const c of [null,{rx_bytes:'01',tx_bytes:'0',scope:'interface'},
  {rx_bytes:'18446744073709551616',tx_bytes:'0',scope:'interface'},
  {rx_bytes:'1',tx_bytes:'2',scope:'unknown'}])
  assert.match(hostCounterLabel(c),/unavailable/);
});
