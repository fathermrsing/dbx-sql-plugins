// DOM integration using this project's trusted script and Go-generated fixture.
// No real browser profile, database or OS keychain is accessed.
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {fileURLToPath,pathToFileURL} from 'node:url';
import path from 'node:path';
const {Window}=await import(pathToFileURL(process.env.HAPPY_DOM_MODULE).href);
const root=path.dirname(path.dirname(fileURLToPath(import.meta.url))),fixture=JSON.parse(await readFile(process.env.LEGACY_FIXTURE,'utf8'));
const html=await readFile(path.join(root,'ui/index.html'),'utf8'),js=await readFile(path.join(root,'ui/app.js'),'utf8');
const win=new Window({url:'http://127.0.0.1:12345/',settings:{enableJavaScriptEvaluation:true,disableJavaScriptFileLoading:true,disableCSSFileLoading:true}});
win.document.write(html);win.Option=function(text,value){const n=win.document.createElement('option');n.textContent=text;n.value=value;return n;};win.TextEncoder=TextEncoder;win.TextDecoder=TextDecoder;
const preferences=new Map(),downloads=[],blobs=new Map();win.URL.createObjectURL=b=>{const id='blob:mock-'+blobs.size;blobs.set(id,b);return id;};win.URL.revokeObjectURL=()=>{};win.HTMLAnchorElement.prototype.click=function(){downloads.push({name:this.download,blob:blobs.get(this.href)});};
win.dbxPlugin={ready:Promise.resolve(),context:{},capabilities:{connectionsApi:true,storage:true},getConnections:async()=>[{id:'demo',name:'Synthetic legacy SQL',dbType:'sqlserver'}],storage:{get:async k=>preferences.get(k),set:async(k,v)=>preferences.set(k,v)},invoke:async(method,p)=>{
 if(method==='deadlock/token/status')return {supported:true,saved:false};
 if(method==='deadlock/read'){
  if(p.rawOnly)return {graphs:[],warnings:[],rawOnly:true,evidence:fixture.evidence.map(e=>({...e,patches:[]}))};
  if(!p.legacyXML)throw Error('XML: element <victim-list> closed by </deadlock>');
  assert.equal(p.token,'mock-secret');return fixture;
 }
 throw Error('Unexpected RPC '+method);
}};
try{
 win.eval(js);await win.happyDOM.waitUntilComplete();await new Promise(r=>setImmediate(r));const $=id=>win.document.getElementById(id);
 $('connection').value='demo';$('token').value='mock-secret';await $('load').onclick();assert.match($('notice').textContent,/victim-list/);assert.equal($('graph').hasAttribute('hidden'),true);
 $('legacy').checked=true;$('legacy').onchange();await $('load').onclick();assert.equal($('graph').querySelectorAll('.edge').length,4);assert.match($('summary').textContent,/已兼容修补/);assert.equal($('xdl').textContent,'导出兼容 XDL');assert.equal($('evidence-card').hidden,false);assert.equal($('original-xml').textContent,fixture.evidence[0].originalXml);
 await $('original-export').onclick();assert.match(downloads.at(-1).name,/\.original\.xml$/);assert.equal(await downloads.at(-1).blob.text(),fixture.evidence[0].originalXml);
 await $('patch-export').onclick();const patches=JSON.parse(await downloads.at(-1).blob.text());assert.equal(patches.originalUtf8SHA256,fixture.evidence[0].id);assert(patches.patches.length>0);
 $('xdl').onclick();assert.match(downloads.at(-1).name,/\.compat\.xdl$/);assert((await downloads.at(-1).blob.text()).includes('</victim-list>'));
 $('svg-export').onclick();assert((await downloads.at(-1).blob.text()).includes('兼容修补视图'));
 await $('raw-load').onclick();assert.equal($('xdl').disabled,true);assert.equal($('original-export').disabled,false);assert.equal($('count').textContent,'—');assert.match($('summary').textContent,/未生成关系图/);assert.equal($('original-xml').textContent,fixture.evidence[0].originalXml);
 const prefs=JSON.stringify([...preferences]);assert(!prefs.includes('mock-secret'));assert(!prefs.includes('<deadlock'));
 console.log('PASS: strict failure → explicit opt-in → marked compatibility graph → original text export exact → patch record → named compatibility XDL/SVG → raw-only has unknown count, no graph. No database/Keychain accessed.');
}finally{await win.happyDOM.close();}
