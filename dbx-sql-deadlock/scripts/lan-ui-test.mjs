import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';

const {Window}=await import(pathToFileURL(process.env.HAPPY_DOM_MODULE).href);
const html=await readFile(new URL('../ui/index.html',import.meta.url),'utf8');
const js=await readFile(new URL('../ui/app.js',import.meta.url),'utf8');
const lan='http://10.42.0.25:5225/mcp';
const prefs=new Map([['deadlock-settings',{endpoint:lan,connectionId:'mock'}]]);
const calls=[],stored=new Set();
const win=new Window({url:'http://127.0.0.1:12345/',settings:{enableJavaScriptEvaluation:true,disableJavaScriptFileLoading:true,disableCSSFileLoading:true}});
win.document.write(html);
win.Option=function(text,value){const o=win.document.createElement('option');o.textContent=text;o.value=value;return o;};
win.TextEncoder=TextEncoder;
win.dbxPlugin={
 ready:Promise.resolve(),context:{},capabilities:{connectionsApi:true,storage:true},
 getConnections:async()=>[{id:'mock',name:'Synthetic SQL',dbType:'sqlserver'}],
 storage:{get:async k=>prefs.get(k),set:async(k,v)=>prefs.set(k,v)},
 invoke:async(method,p)=>{
  calls.push([method,p]);
  if(method==='deadlock/token/status'){assert.equal(p.token,'');return {supported:true,saved:stored.has(p.target.endpoint)};}
  if(method==='deadlock/read')return {graphs:[],warnings:[],evidence:[]};
  if(method==='deadlock/token/save'){stored.add(p.target.endpoint);return {supported:true,saved:true};}
  throw Error('Unexpected RPC '+method);
 }
};
try{
 win.eval(js);await win.happyDOM.waitUntilComplete();await new Promise(r=>setImmediate(r));
 const $=id=>win.document.getElementById(id);
 const reads=()=>calls.filter(([m])=>m==='deadlock/read').map(([,p])=>p);
 const address=async inp=>{$('endpoint').value=inp;$('endpoint').oninput();await $('endpoint').onchange();};
 assert.equal($('endpoint').value,lan);
 assert.equal($('private-http-note').hidden,false);
 assert.equal($('allow-private-http').checked,false);
 assert.equal(reads().length,0);
 $('token').value='for-this-endpoint';$('remember').checked=true;
 await $('load').onclick();await $('raw-load').onclick();
 assert.equal(reads().length,0);assert.match($('notice').textContent,/允许此地址使用内网 HTTP/);
 $('allow-private-http').checked=true;$('allow-private-http').onchange();
 await $('load').onclick();
 assert.equal(reads().length,1);
 assert.deepEqual({...reads()[0].target},{endpoint:lan,connectionId:'mock',allowPrivateHTTP:true});
 assert.equal(reads()[0].token,'for-this-endpoint');assert(stored.has(lan));
 assert.equal($('token').value,'');
 assert.equal(prefs.get('deadlock-settings').endpoint,lan);
 assert(!JSON.stringify([...prefs]).includes('for-this-endpoint'));
 assert(!Object.hasOwn(prefs.get('deadlock-settings'),'allowPrivateHTTP'));
 $('token').value='do-not-reuse';
 await address('http://10.42.0.26:5225/mcp');
 assert.equal($('allow-private-http').checked,false);assert.equal($('token').value,'');
 await $('load').onclick();assert.equal(reads().length,1);
 await address(lan);assert.equal($('allow-private-http').checked,false);assert.equal($('remember').checked,true);
 await address('http://127.0.0.1:5225/mcp');
 assert.equal($('private-http-note').hidden,true);
 await $('load').onclick();assert.equal(reads().length,2);assert.equal(reads()[1].target.allowPrivateHTTP,false);
 console.log('PASS: LAN consent starts unchecked, gates both reads, resets on endpoint change, and is not persisted; loopback works without consent. Token stays address-scoped.');
}finally{await win.happyDOM.close();}
