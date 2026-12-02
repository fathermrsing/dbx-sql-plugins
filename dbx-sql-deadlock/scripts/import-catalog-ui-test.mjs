import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';

const {Window}=await import(pathToFileURL(process.env.HAPPY_DOM_MODULE).href);
const html=await readFile(new URL('../ui/index.html',import.meta.url),'utf8'),js=await readFile(new URL('../ui/app.js',import.meta.url),'utf8');
const {imported,namedImport}=JSON.parse(await readFile(process.env.IMPORT_FIXTURE,'utf8'));
const raw=imported.evidence[0].originalXml;
const win=new Window({url:'http://127.0.0.1:12345/',settings:{enableJavaScriptEvaluation:true,disableJavaScriptFileLoading:true,disableCSSFileLoading:true}});
win.document.write(html);
win.Option=function(text,value){const o=win.document.createElement('option');o.textContent=text;o.value=value;return o;};
win.TextEncoder=TextEncoder;
const calls=[],prefs=new Map(),downloads=[];
win.URL.createObjectURL=blob=>{downloads.push(blob);return 'blob:mock';};win.URL.revokeObjectURL=()=>{};
win.HTMLAnchorElement.prototype.click=()=>{};
win.dbxPlugin={
 ready:Promise.resolve(),context:{},capabilities:{connectionsApi:true,storage:true},
 getConnections:async()=>['original','other'].map(id=>({id,name:'Mock '+id,dbType:'sqlserver'})),
 storage:{get:async k=>prefs.get(k),set:async(k,v)=>prefs.set(k,v)},
 invoke:async(method,p)=>{
  calls.push([method,p]);
  if(method==='deadlock/token/status')return {supported:true,saved:false};
  if(method==='deadlock/parse'){assert.equal(p.token,'');assert.equal(p.legacyXML,true);assert.equal(p.xml,raw);return structuredClone(imported);}
  if(method==='deadlock/catalog/import'){
   assert.equal(p.confirmSource,true);assert.equal(p.target.connectionId,'original');assert.equal(p.token,'synthetic');
   assert.equal(p.xml,undefined);
   assert.deepEqual(JSON.parse(JSON.stringify(p.importLookup)),{
    waits:['KEY: 7:72057596000000000 (a123b456c789)','KEY: 7:72057596000032768 (f123e456d789)'],
    resources:[
     {kind:'keylock',databaseId:'7',hobtId:'72057596000000000',objectId:''},
     {kind:'keylock',databaseId:'7',hobtId:'72057596000032768',objectId:''}
    ],waiters:[[0,0],[1,1]]
   });
   return namedImport;
  }
  throw Error('Unexpected RPC '+method);
 }
};

try{
 win.eval(js);await win.happyDOM.waitUntilComplete();await new Promise(r=>setImmediate(r));
 const $=id=>win.document.getElementById(id);
 const lookups=()=>calls.filter(([m])=>m==='deadlock/catalog/import').length;
 $('paste-open').onclick();$('paste-text').value=raw;$('paste-legacy').checked=true;
 await $('paste-form').onsubmit({preventDefault(){}});
 assert.equal(lookups(),0);assert.equal($('graph').querySelectorAll('.edge').length,4);
 assert.equal($('catalog-import').hidden,false);
 assert.match($('graph').textContent,/对象名称未解析/);
 assert.equal($('original-xml').textContent,raw);
 await $('catalog-import').onclick();assert.match($('notice').textContent,/请选择 SQL Server/);
 $('connection').value='original';$('connection').onchange();
 $('token').value='synthetic';$('token').oninput();
 assert.equal($('graph').querySelectorAll('.edge').length,4);assert.equal($('original-xml').textContent,raw);
 await $('catalog-import').onclick();
 assert.equal($('catalog-dialog').open,true);assert.match($('catalog-target').textContent,/Mock original/);
 $('catalog-cancel').onclick();assert.equal(lookups(),0);
 await $('catalog-import').onclick();
 await $('catalog-form').onsubmit({preventDefault(){}});
 assert.equal(lookups(),1);assert.match($('notice').textContent,/2\/2 个锁资源/);
 assert.match($('graph').textContent,/sales\.Orders/);
 assert.match($('graph').textContent,/PK_Orders/);
 assert.match($('processes').textContent,/sales\.Orders/);
 assert.match($('warnings').textContent,/补查实例：MOCK-SQL/);
 assert.equal($('original-xml').textContent,raw);
 $('xdl').onclick();assert((await downloads.at(-1).text()).includes(imported.graphs[0].xml));
 assert(!(await downloads.at(-1).text()).includes('PK_Orders'));
 assert(!JSON.stringify([...prefs]).includes('synthetic query'));
 $('search').value='warehouseinventory';$('search').oninput();assert.equal($('events').querySelectorAll('button').length,1);
 $('search').value='';$('search').oninput();
 $('connection').value='other';$('connection').onchange();
 assert.equal(lookups(),1);assert.doesNotMatch($('graph').textContent,/sales\.Orders/);
 assert.equal($('graph').querySelectorAll('.edge').length,4);assert.equal($('original-xml').textContent,raw);
 console.log('PASS: offline malformed import → explicit confirmation/cancel → identifiers only → readable labels and unchanged exports → new connection drops only lookup labels.');
}finally{await win.happyDOM.close();}
