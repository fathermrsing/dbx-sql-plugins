import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';

const {Window}=await import(pathToFileURL(process.env.HAPPY_DOM_MODULE).href);
const html=await readFile(new URL('../ui/demo.html',import.meta.url),'utf8');
const js=await readFile(new URL('../ui/app.js',import.meta.url),'utf8');
const demo=await readFile(new URL('../ui/demo-data.js',import.meta.url),'utf8');
const win=new Window({url:'http://127.0.0.1:12345/',settings:{enableJavaScriptEvaluation:true,disableJavaScriptFileLoading:true,disableCSSFileLoading:true}});
win.document.write(html);
win.TextEncoder=TextEncoder;
win.Option=function(text,value){const o=win.document.createElement('option');o.textContent=text;o.value=value;return o;};
win.dbxPlugin={ready:Promise.resolve(),context:{},capabilities:{connectionsApi:true},getConnections:async()=>[],invoke:async()=>({supported:false,saved:false})};
win.__DEADLOCK_DEMO=true;
const blobs=[];
win.URL.createObjectURL=b=>{blobs.push(b);return 'blob:mock';};
win.URL.revokeObjectURL=()=>{};win.HTMLAnchorElement.prototype.click=()=>{};

try{
 win.eval(demo);
 const g=win.__DEMO_DATA.graphs[0];
 const [a,b]=g.processes,[x,y]=g.resources;
 for(const edge of g.edges)if(edge.kind==='owner'&&edge.process===a.id)edge.mode='S';
 win.eval(js+';window.renderTestGraph=renderSelected;');await win.happyDOM.waitUntilComplete();await new Promise(r=>setImmediate(r));
 const $=id=>win.document.getElementById(id),graph=$('graph');
 const labels=()=>[...graph.querySelectorAll('.edge-label')];
 const texts=()=>labels().map(n=>n.textContent).sort();
 assert.deepEqual(texts(),['持有 S','持有 X','等待 S','等待 X'].sort());
 assert.equal(graph.querySelectorAll('.edge.dim').length,0);
 for(const p of [a,b]){
  const pc=graph.querySelector(`g.node[data-process="${p.id}"] circle.shape`);
  const owned=labels().filter(l=>l.dataset.process===p.id).sort((l,r)=>Number(l.getAttribute('y'))-Number(r.getAttribute('y')));
  assert.equal(owned.length,2);
  const [wait,hold]=owned;
  assert.match(wait.textContent,/^等待/);assert.match(hold.textContent,/^持有/);
  for(const label of owned){
   const right=Number(pc.getAttribute('cx'))+Number(pc.getAttribute('r'));
   const x=Number(label.getAttribute('x'));
   assert(x>right&&x<right+40,'align labels beside the source session circle');
  }
  assert.equal(Number(hold.getAttribute('y'))-Number(wait.getAttribute('y')),26);
 }
 graph.querySelector(`g.node[data-resource="${x.id}"]`).onclick();
 assert(graph.querySelectorAll('.edge.dim').length>0,'selection still dims unrelated edges');
 assert.equal(graph.querySelectorAll('.edge-label.dim').length,0,'selection never dims labels');
 graph.querySelector(`g.node[data-process="${b.id}"]`).onclick();
 assert.equal(graph.querySelectorAll('.edge-label.dim').length,0);
 assert.deepEqual(texts(),['持有 S','持有 X','等待 S','等待 X'].sort());
 $('svg-export').onclick();
 const exportText=await blobs.at(-1).text();
 for(const text of texts())assert(exportText.includes(text));
 assert(!/class="[^"]*\bdim\b/.test(exportText));

 const dense=structuredClone(g);
 dense.edges=Array.from({length:9},(_,i)=>({process:a.id,resource:i%2?x.id:y.id,kind:i<3?'waiter':'owner',mode:'X',request:''}));
 dense.edges.push({process:b.id,resource:x.id,kind:'owner',mode:'S',request:''});
 win.renderTestGraph(dense);
 assert.equal(labels().length,10);
 const ys=labels().filter(l=>l.dataset.process===a.id).map(l=>Number(l.getAttribute('y')));
 for(let i=1;i<ys.length;i++)assert(ys[i]-ys[i-1]>=26);
 assert(Number(labels().at(-1).getAttribute('y'))>ys.at(-1)+26);
 assert(!Array.from(graph.querySelectorAll('.edge')).some(path=>path.getAttribute('d').includes('NaN')));
 console.log('PASS: readable default labels beside both sessions; distinct lanes for parallel edges; selection and SVG keep all captions.');
}finally{await win.happyDOM.close();}
