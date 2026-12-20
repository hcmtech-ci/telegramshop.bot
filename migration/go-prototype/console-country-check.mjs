import assert from 'node:assert/strict';
import {readFile,readdir} from 'node:fs/promises';
import {countries} from './console-ui/country-catalog.js';

const dir=new URL('./console-ui/flags/',import.meta.url);
assert.equal(countries.length,249);
assert.equal(new Set(countries.map(c=>c.code)).size,249);
const files=new Set(await readdir(dir));
for(const {code,name} of countries){
 assert.match(code,/^[A-Z]{2}$/);assert.ok(name.trim());
 const file=code.toLowerCase()+'.svg';assert.ok(files.has(file),file);
 const svg=await readFile(new URL(file,dir),'utf8');
 assert.match(svg,/<svg\b/);assert.doesNotMatch(svg,/<script\b|\bon\w+\s*=|(?:href|src)\s*=\s*["'](?!#)/i,code);
}
console.log('249 unique countries and local SVG flags verified');
