// Render backend-generated synthetic data in an isolated DOM.
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {fileURLToPath,pathToFileURL} from 'node:url';
import path from 'node:path';

const {Window}=await import(pathToFileURL(process.env.HAPPY_DOM_MODULE).href);
const root=path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const html=await readFile(path.join(root,'ui/index.html'),'utf8');
const js=await readFile(path.join(root,'ui/app.js'),'utf8');
const {named,offline}=JSON.parse(await readFile(process.env.CATALOG_FIXTURE,'utf8'));
const win=new Window({url:'http://127.0.0.1:12345/',settings:{enableJavaScriptEvaluation:true,disableJavaScriptFileLoading:true,disableCSSFileLoading:true}});
win.document.write(html);
win.Option=function(text,value){const o=win.document.createElement('option');o.textContent=text;o.value=value;return o;};
win.TextEncoder=TextEncoder;
const downloads=[],reads=[],parses=[],preferences=new Map();
let nextNamed=named;
win.URL.createObjectURL=b=>{downloads.push(b);return 'blob:mock';};win.URL.revokeObjectURL=()=>{};
win.HTMLAnchorElement.prototype.click=()=>{};
win.dbxPlugin={
 ready:Promise.resolve(),context:{connectionId:'mock'},capabilities:{connectionsApi:true,storage:true},
 getConnections:async()=>[{id:'mock',name:'Synthetic SQL',dbType:'sqlserver'}],
 storage:{get:async k=>preferences.get(k),set:async(k,v)=>preferences.set(k,v)},
 invoke:async(method,p)=>{
  if(method==='deadlock/token/status')return {supported:false,saved:false};
  if(method==='deadlock/read'){reads.push(p);return p.resolveNames?nextNamed:offline;}
  if(method==='deadlock/parse'){parses.push(p);return offline;}
  throw Error('Unexpected RPC '+method);
 }
};

try{
 win.eval(js);await win.happyDOM.waitUntilComplete();await new Promise(r=>setImmediate(r));
 const $=id=>win.document.getElementById(id);
 const resource=i=>$('graph').querySelectorAll('.node[data-resource]')[i];

 assert.equal($('resolve-names').checked,true);
 await $('load').onclick();
 assert.equal(reads[0].resolveNames,true);
 assert.match(resource(0).textContent,/DemoDB · 当前目录/);
 assert.match(resource(0).textContent,/sales\.Orders/);
 assert.match(resource(0).textContent,/PK_Orders/);
 assert.match(resource(0).textContent,/键锁 · 分区 2/);
 assert.match(resource(1).textContent,/堆（无索引）/);
 resource(1).onclick();
 assert.match($('details').textContent,/WarehouseInventory/);
 assert.match($('details').textContent,/原始 XML 属性.*DemoDB\.dbo\.Inventory/);
 assert.match($('processes').textContent,/DemoDB \/ sales\.Orders \/ PK_Orders \/ 分区 2/);
 $('processes').querySelector('tbody tr').onclick();
 assert.match($('details').textContent,/KEY: 7:72057596000000000 \(a123b456c789\)/);
 $('svg-export').onclick();assert.match(await downloads.at(-1).text(),/当前目录名称仅供参考/);
 $('xdl').onclick();assert((await downloads.at(-1).text()).includes(named.graphs[0].xml));

 $('resolve-names').checked=false;$('resolve-names').onchange();
 assert.equal(reads.length,1);
 await $('load').onclick();
 assert.equal(reads[1].resolveNames,false);
 assert.equal(preferences.get('deadlock-settings').resolveNames,false);
 assert.match(resource(1).textContent,/XML 捕获名称.*DemoDB\.dbo\.Inventory/);

 $('resolve-names').checked=true;
 $('paste-open').onclick();$('paste-text').value=offline.graphs[0].xml;
 await $('paste-form').onsubmit({preventDefault(){}});
 assert.equal(reads.length,2);assert.equal(parses.length,1);
 assert.equal(parses[0].token,'');assert.equal(parses[0].resolveNames,undefined);
 assert.match($('instance').textContent,/未联系数据库/);
 assert.match($('processes').textContent,/DemoDB\.dbo\.Inventory \/ PK_Inventory · XML 捕获/);

 nextNamed=structuredClone(named);
 const markup='<img src=x onerror=alert(1)>';
 nextNamed.graphs[0].resources[0].resolved.objectName=markup;
 await $('load').onclick();resource(0).onclick();
 assert.match($('details').textContent,/<img src=x onerror=alert\(1\)>/);
 assert.equal($('details').querySelector('img'),null);assert.equal($('graph').querySelector('img'),null);
 console.log('PASS: catalog labels, original fields, heap, SVG/XDL, opt-out, offline paste, and literal rendering of catalog names.');
}finally{await win.happyDOM.close();}
