'use strict';
const $=id=>document.getElementById(id),host=window.dbxPlugin,NS='http://www.w3.org/2000/svg';
let importLabel='',activeSnapshot='',epoch=0,searchMatches=null,searchTicket=0,searchTimer=null;
let captures=[],baseWarnings=[],busy=false,graphs=[],selected=null,scale=1,pan={x:0,y:0},drag=null,vaultSupported=false,savedToken=false,viewWidth=850,viewHeight=440;
const endpointValue=()=>$('endpoint').value.trim();
const privateHTTP=endpoint=>/^http:\/\/(?:10\.\d{1,3}|192\.168|172\.(?:1[6-9]|2\d|3[01]))\.\d{1,3}\.\d{1,3}(?=[:/]|$)/i.test(endpoint);
let credentialEndpoint=endpointValue(),consentedEndpoint='';
const target=()=>({endpoint:endpointValue(),connectionId:$('connection').value});
function updateEndpoint(){
 const endpoint=endpointValue();
 $('private-http-note').hidden=!privateHTTP(endpoint);
 if(endpoint===credentialEndpoint)return false;
 credentialEndpoint=endpoint;consentedEndpoint='';$('allow-private-http').checked=false;
 $('token').value='';savedToken=false;vaultSupported=false;
 credentialDisplay();
 return true;
}
function notice(text,error=false){$('notice').textContent=text;$('notice').classList.toggle('error',error);}
function controls(){const lookup=$('catalog-import');lookup.hidden=!importLabel||!selected||!!window.__DEADLOCK_DEMO;for(const el of document.querySelectorAll('button,select,input,textarea'))el.disabled=busy;$('load').disabled=busy||!host;lookup.disabled=busy||!host||lookup.hidden;$('import').disabled=busy||!host;$('paste-open').disabled=busy||!host;$('raw-load').disabled=busy||!host;for(const id of ['original-export','patch-export','evidence-select'])$(id).disabled=busy||!captures.length;$('remember').disabled=busy||!vaultSupported;$('forget').disabled=busy||!savedToken;for(const id of ['xdl','svg-export','xml-toggle','zoom-in','zoom-out','fit'])$(id).disabled=busy||!selected;$('svg-export').disabled=busy||!selected||$('graph').hasAttribute('hidden');}
async function run(fn){if(busy)return;busy=true;controls();try{await fn();}catch(e){notice(e.message||String(e),true);if($('paste-dialog').open)$('paste-progress').textContent=e.message||String(e);}finally{busy=false;controls();}}
async function call(method,params={}){if(!host)throw Error('请在 DBX 插件工作台打开');const args={target:target(),token:$('token').value,...params};if(new TextEncoder().encode(JSON.stringify(args)).length>6*1024*1024)throw Error('请求超过安全传输限制，请导入更小的 XML 文件');return host.invoke('deadlock/'+method,args,{timeoutMs:90000});}
function clear(){clearTimeout(searchTimer);const old=activeSnapshot;activeSnapshot='';importLabel='';epoch++;searchTicket++;searchMatches=null;if(old&&host)call('data/release',{snapshotId:old,token:''}).catch(()=>{});captures=[];$('evidence-card').hidden=true;$('original-xml').textContent='';$('patch-summary').textContent='';$('evidence-select').replaceChildren();baseWarnings=[];graphs=[];selected=null;$('events').replaceChildren();$('count').textContent='0';$('title').textContent='等待关系图';$('summary').textContent='尚未读取当前连接的死锁记录。';$('graph').replaceChildren();$('graph').setAttribute('hidden','');$('raw').textContent='';$('raw').hidden=true;$('graph-empty').hidden=false;$('graph-empty').querySelector('p').textContent='读取后，在这里查看持有与等待关系。';$('details').replaceChildren(node('h3','节点详情'),node('p','点击会话查看执行 SQL，点击资源查看锁与等待者。'));$('processes').replaceChildren(node('p','没有选中的死锁记录。','empty'));$('warnings').replaceChildren();$('instance').textContent='未连接实例 · 支持离线导入';controls();}
function node(tag,text='',className=''){const n=document.createElement(tag);n.textContent=text;if(className)n.className=className;return n;}
function svg(tag,attrs={},text){const n=document.createElementNS(NS,tag);for(const [k,v]of Object.entries(attrs))n.setAttribute(k,v);if(text!==undefined)n.textContent=text;return n;}
function timestamp(s){if(!s)return '时间未提供（导入文件）';const d=new Date(s);return Number.isNaN(+d)?s:d.toLocaleString('zh-CN',{hour12:false});}
function warn(lines){$('warnings').replaceChildren(...[...new Set(lines||[])].map(x=>node('p','• '+x)));}
const lockNames={keylock:'键锁',objectlock:'对象锁',pagelock:'页锁',ridlock:'行锁 (RID)',hobtlock:'HoBT 锁'};
function lockName(r){return Object.hasOwn(lockNames,r.kind)?lockNames[r.kind]:r.kind;}
function currentObject(n){return n?.schemaName&&n?.objectName?`${n.schemaName}.${n.objectName}`:'';}
function currentIndex(n){return n?.indexId===0?'堆（无索引）':(n?.indexName||'');}
function partitionLabel(n){return n?.partition>0?'分区 '+n.partition:'';}
function resourceView(r){
 const n=r.resolved,a=r.attrs,object=currentObject(n),partition=partitionLabel(n);
 if(object)return [n.databaseName+' · 当前目录',object,currentIndex(n),[lockName(r),partition].filter(Boolean).join(' · ')];
 if(a.objectname||a.indexname)return ['XML 捕获名称',a.objectname||'对象名称未提供',a.indexname||'',lockName(r)];
 return [n?.databaseName?n.databaseName+' · 当前目录':'数据库 ID '+(a.dbid||n?.databaseId||'—'),'对象名称未解析','',lockName(r)];
}
function lookupLabel(n){return [n?.databaseName,currentObject(n),currentIndex(n),partitionLabel(n)].filter(Boolean).join(' / ');}
function waitView(p,resource){
 const n=p.waitResolved;
 if(currentObject(n))return lookupLabel(n)+' · 当前目录';
 if(resource?.attrs.objectname)return [resource.attrs.objectname,resource.attrs.indexname].filter(Boolean).join(' / ')+' · XML 捕获';
 if(n?.databaseName)return n.databaseName+' · 当前目录（对象未解析）';
 return p.attrs.waitresource?'对象名称未解析':'';
}
function renderLookup(box,n,title){
 if(!n)return;
 box.append(node('h4',title));
 const dl=node('dl');
 for(const [k,v]of [['库名',n.databaseName],['对象',currentObject(n)],['索引',currentIndex(n)],['分区',n.partition||''],['数据库 ID',n.databaseId||''],['对象 ID',n.objectId],['索引 ID',n.indexId>=0?String(n.indexId):''],['HoBT ID',n.hobtId]])if(v)dl.append(node('dt',k),node('dd',v));
 box.append(dl);
 if(n.note)box.append(node('p',n.note,'lookup-note'));
}
function singleWaitResources(g){
 const ids=new Map(),resources=new Map(g.resources.map(r=>[r.id,r]));
 for(const e of g.edges)if(e.kind==='waiter'){if(!ids.has(e.process))ids.set(e.process,e.resource);else if(ids.get(e.process)!==e.resource)ids.set(e.process,null);}
 return new Map([...ids].map(([p,id])=>[p,resources.get(id)]));
}
function clipLabel(s,width){
 let out='',used=0;
 for(const ch of s){used+=ch.codePointAt(0)>255?2:1;if(used>width)return out+'…';out+=ch;}
 return out;
}
function drawEvents(){const q=$('search').value.toLowerCase();$('events').replaceChildren();let shown=0;for(const g of graphs){if(q&&(activeSnapshot?(searchMatches!==null&&!searchMatches.has(g.id)&&!matchesLookup(g,q)):!JSON.stringify([g.timestamp,g.processes,g.resources]).toLowerCase().includes(q)))continue;shown++;const b=node('button','','event'+(g===selected?' active':''));b.append(node('strong',(g.repaired?'⚠ 兼容修补 · ':'')+timestamp(g.timestamp)),node('small',`${g.processCount??g.processes.length} 个执行线程 · ${g.resourceCount??g.resources.length} 个锁资源`),node('small','牺牲者：'+g.processes.filter(p=>p.victim).map(p=>p.attrs.spid?'SPID '+p.attrs.spid:p.id).join('、'),'event-victim'),node('small',g.source));b.onclick=()=>run(()=>select(g));$('events').append(b);}if(!shown)$('events').append(node('p',q?'没有匹配记录。':'未找到当前可见窗口内的死锁；不代表过去从未发生。','empty'));$('count').textContent=graphs.length;}
async function setRecords(r){activeSnapshot=r.snapshotId||'';captures=r.evidence||[];renderEvidence();graphs=r.graphs||[];baseWarnings=r.warnings||[];drawEvents();warn(baseWarnings);if(r.identity)$('instance').textContent=`${r.identity.server_name} · ${r.identity.product_version}\n${r.identity.login_name}`;if(graphs.length)await select(graphs[0]);else if(r.rawOnly){$('count').textContent='—';$('events').replaceChildren(node('p','已获取原始文本；尚未解析死锁数量。','empty'));$('graph-empty').querySelector('p').textContent='仅获取原始捕获文本，未解析，不能据此判断死锁数量。';$('summary').textContent='请在下方导出原始 XML；未生成关系图。';}else{$('graph-empty').querySelector('p').textContent='当前可见窗口中没有死锁记录。历史可能已覆盖，也可能未采集。';$('summary').textContent='未找到可见记录；这不是“实例从未发生死锁”的结论。';}controls();}
function renderSelected(g){selected=g;drawEvents();warn([...baseWarnings,...g.warnings,...(g.importLookupWarnings||[]),...(g.catalogNote?[g.catalogNote]:[])]);$('title').textContent=timestamp(g.timestamp);$('summary').textContent=`${g.repaired?'⚠ 已兼容修补 · ':''}${g.source} · ${g.processes.length} 个执行线程 / ${g.resources.length} 个资源 / ${g.edges.length} 条关系`;$('raw').textContent=g.xml;$('raw').hidden=true;$('xml-toggle').textContent=g.repaired?'查看兼容 XML':'查看 XML';$('xdl').textContent=g.repaired?'导出兼容 XDL':'导出 XDL';if(g.evidenceId){$('evidence-select').value=g.evidenceId;showEvidence();}document.querySelector('.graph-layout').hidden=false;renderGraph(g);renderProcesses(g);inspect('process',g.processes.find(p=>p.victim)?.id||g.processes[0]?.id);for(const n of $('graph').querySelectorAll('.dim'))n.classList.remove('dim');controls();}
// Keep edge captions in a short, parallel lane beside each session.
function sessionEdgeLayout(g){
 const resourceIDs=new Set(g.resources.map(r=>r.id)),groups=new Map(g.processes.map(p=>[p.id,{waiter:[],owner:[]}]));
 for(const [index,e]of g.edges.entries()){
  const group=groups.get(e.process);
  if(group&&resourceIDs.has(e.resource))group[e.kind==='owner'?'owner':'waiter'].push(index);
 }
 const positions=new Map(),lanes=new Map();
 let rowTop=27;
 for(const [id,group]of groups){
  const ordered=[...group.waiter,...group.owner];
  const span=Math.max(0,ordered.length-1)*26;
  const height=Math.max(155,span+56);
  positions.set(id,{x:155,y:rowTop+height/2});
  ordered.forEach((index,i)=>{
   const lone=g.edges[index].kind==='owner'?13:-13;
   const dy=ordered.length===1?lone:i*26-span/2;
   // Fan out if the label rows extend beyond the circle. Ports stay on
   // the circle, in the same order as the readable caption lanes.
   const portDY=span>104?dy*104/span:dy;
   lanes.set(index,{dy,portDY});
  });
  rowTop+=height;
 }
 return {positions,lanes,bottom:rowTop+63};
}
function renderGraph(g){const root=$('graph');root.replaceChildren();$('graph-empty').hidden=true;root.removeAttribute('hidden');scale=1;pan={x:0,y:0};if(g.processes.length+g.resources.length>80){root.setAttribute('hidden','');$('graph-empty').hidden=false;$('graph-empty').querySelector('p').textContent='超过 80 个节点，暂不绘图；请查看会话表和 XML，避免把简化图误认为完整图。';return;}
 const {positions:pPos,lanes,bottom}=sessionEdgeLayout(g),rPos=new Map();
 g.resources.forEach((r,i)=>rPos.set(r.id,{x:645,y:105+i*155}));
 viewHeight=Math.max(440,bottom,g.resources.length*155+90);
 root.setAttribute('viewBox',`0 0 ${viewWidth} ${viewHeight}`);
 const defs=svg('defs');for(const [kind,color]of [['owner','#147e8b'],['waiter','#ad7624']]){const m=svg('marker',{id:'arrow-'+kind,viewBox:'0 0 10 10',refX:9,refY:5,markerWidth:7,markerHeight:7,orient:'auto-start-reverse'});m.append(svg('path',{d:'M 0 0 L 10 5 L 0 10 z',fill:color}));defs.append(m);}root.append(defs);
 const viewport=svg('g',{id:'viewport'});root.append(viewport);const annotations=[g.repaired?'兼容修补视图 · 原文与修补记录另行保存':'',g.catalogNote?'当前目录名称仅供参考，不代表历史名称':''].filter(Boolean);if(annotations.length)viewport.append(svg('text',{x:425,y:15,'text-anchor':'middle','font-size':11,fill:g.repaired?'#b84e5e':'#526a7a'},annotations.join(' | ')));
 const labels=svg('g',{class:'edge-labels','pointer-events':'none'});
 for(const [i,e]of g.edges.entries()){
  const p=pPos.get(e.process),r=rPos.get(e.resource),lane=lanes.get(i);
  if(!p||!r||!lane)continue;
  const owner=e.kind==='owner',color=owner?'#147e8b':'#ad7624';
  const sy=p.y+lane.dy,py=p.y+lane.portDY,px=p.x+Math.sqrt(62**2-lane.portDY**2)+1;
  const lead=p.x+78,bend=p.x+216,rx=r.x-117,ry=r.y+(owner?13:-13);
  const d=owner?`M ${rx} ${ry} C ${rx-65} ${ry}, ${bend+65} ${sy}, ${bend} ${sy} L ${lead} ${sy} L ${px} ${py}`:
    `M ${px} ${py} L ${lead} ${sy} L ${bend} ${sy} C ${bend+65} ${sy}, ${rx-65} ${ry}, ${rx} ${ry}`;
  const label=`${owner?'持有':'等待'} ${e.mode||'—'}`;
  const path=svg('path',{d,class:'edge '+e.kind,stroke:color,'stroke-width':2,fill:'none','stroke-dasharray':owner?'none':'7 5','marker-end':`url(#arrow-${e.kind})`});
  path.dataset.process=e.process;path.dataset.resource=e.resource;
  path.append(svg('title',{},e.request?label+' · '+e.request:label));
  viewport.append(path);
  const text=svg('text',{class:'edge-label',x:p.x+89,y:sy-5,'font-size':13,'font-weight':650,fill:owner?'#126671':'#855617','paint-order':'stroke',stroke:'#f8fbfd','stroke-width':3,'stroke-linejoin':'round'},clipLabel(label,19));
  text.dataset.process=e.process;text.dataset.resource=e.resource;
  labels.append(text);
 }
 viewport.append(labels);
 viewport.append(svg('text',{x:155,y:30,'text-anchor':'middle','font-size':12,fill:'#637b8a'},'执行线程 / 会话'),svg('text',{x:645,y:30,'text-anchor':'middle','font-size':12,fill:'#637b8a'},'锁资源'));
 for(const p of g.processes){const pos=pPos.get(p.id),group=svg('g',{class:'node',tabindex:0,role:'button','aria-label':`会话 ${p.attrs.spid||p.id}${p.victim?' 牺牲者':''}`});group.dataset.process=p.id;if(p.victim)group.append(svg('circle',{cx:pos.x,cy:pos.y,r:70,fill:'none',stroke:'#b84e5e','stroke-width':2,'stroke-dasharray':'4 3'}));group.append(svg('circle',{class:'shape',cx:pos.x,cy:pos.y,r:62,fill:p.victim?'#fff0f1':'#eaf5f7',stroke:p.victim?'#b84e5e':'#147e8b','stroke-width':2}));group.append(svg('text',{x:pos.x,y:pos.y-12,'text-anchor':'middle','font-size':18,fill:'#183044'},p.attrs.spid?'SPID '+p.attrs.spid:'未知会话'),svg('text',{x:pos.x,y:pos.y+10,'text-anchor':'middle','font-size':11,fill:'#637b8a'},'ECID '+(p.attrs.ecid||'—')),svg('text',{x:pos.x,y:pos.y+31,'text-anchor':'middle','font-size':11,fill:p.victim?'#b84e5e':'#147e8b'},p.victim?'死锁牺牲者':p.attrs.status||'已捕获'));group.onclick=()=>inspect('process',p.id);group.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();inspect('process',p.id);}};viewport.append(group);}
 for(const r of g.resources){
  const pos=rPos.get(r.id),lines=resourceView(r),raw=Object.entries(r.attrs).filter(([k])=>['objectname','indexname','dbid','hobtid','objid','associatedObjectId','fileid','pageid'].includes(k)).map(([k,v])=>k+' = '+v);
  const label=lines.filter(Boolean).join(' / '),group=svg('g',{class:'node',tabindex:0,role:'button','aria-label':label});
  group.dataset.resource=r.id;
  group.append(svg('title',{},[label,...raw,r.resolved?.note].filter(Boolean).join('\n')),svg('rect',{class:'shape',x:pos.x-115,y:pos.y-49,width:230,height:98,rx:7,fill:'#fffaf0',stroke:'#bb9659','stroke-width':2}));
  for(const [i,y,size,color,budget]of [[0,-28,10,'#8b6327',34],[1,-7,14,'#183044',24],[2,13,11,'#3d576a',30],[3,32,10,'#8b6327',34]])if(lines[i]){
   group.append(svg('text',{x:pos.x,y:pos.y+y,'text-anchor':'middle','font-size':size,'font-weight':i===1?600:400,fill:color},clipLabel(lines[i],budget)));
  }
  group.onclick=()=>inspect('resource',r.id);
  group.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();inspect('resource',r.id);}};
  viewport.append(group);
 }
}
function inspect(kind,id){if(!selected||!id)return;const p=selected.processes.find(p=>p.id===id),r=selected.resources.find(r=>r.id===id),item=kind==='process'?p:r;if(!item)return;const box=$('details');box.replaceChildren(node('h3',kind==='process'?`SPID ${p.attrs.spid||'未知'} · ECID ${p.attrs.ecid||'—'}`:r.kind+' · 锁资源'));if(kind==='process'){
 if(p.victim)box.append(node('span','死锁牺牲者','pill'));
 const waiting=waitView(p,singleWaitResources(selected).get(p.id));
 if(waiting)box.append(node('h4','等待资源'),node('p',waiting,'lookup-value'));
 renderLookup(box,p.waitResolved,'等待资源 · 当前目录解析');
}else{
 const [,object,index,lock]=resourceView(r);
 box.append(node('p',[object,index,lock].filter(Boolean).join(' / '),'lookup-value'));
 renderLookup(box,r.resolved,'锁资源 · 当前目录解析');
}
box.append(node('h4','原始 XML 属性'));
const dl=node('dl');for(const [key,value]of Object.entries(item.attrs)){dl.append(node('dt',key),node('dd',value));}box.append(dl);const links=selected.edges.filter(e=>kind==='process'?e.process===id:e.resource===id);box.append(node('h4','持有 / 等待关系'));for(const e of links){const proc=selected.processes.find(p=>p.id===e.process),resource=selected.resources.find(r=>r.id===e.resource);box.append(node('p',`${e.kind==='owner'?'持有':'等待'} ${e.mode} · SPID ${proc?.attrs.spid||e.process} ⇄ ${(resource&&(lookupLabel(resource.resolved)&&currentObject(resource.resolved)?lookupLabel(resource.resolved):resource.attrs.objectname||lockName(resource)))||e.resource}${e.request?' · '+e.request:''}`));}if(kind==='process'){box.append(node('h4','执行栈'));for(const f of p.frames){box.append(node('p',`${f.attrs.procname||'批次'} · 行 ${f.attrs.line||'未知'}`),node('pre',f.sql||'未捕获 SQL'));}box.append(node('h4','输入批次 inputbuf'),node('pre',p.input||'未捕获输入批次'));}if(selected.warnings.length)box.append(node('h4','XML 完整性提醒'),...selected.warnings.map(w=>node('p',w)));for(const n of $('graph').querySelectorAll('.node, .edge')){const related=kind==='process'?n.dataset.process===id:n.dataset.resource===id;n.classList.toggle('dim',!related);n.classList.toggle('selected',related&&n.classList.contains('node'));}}
function renderProcesses(g){const waitResources=singleWaitResources(g),table=node('table'),head=node('thead'),row=node('tr');for(const h of ['会话 / 线程','牺牲者','登录 / 主机','事务 / 隔离级别','等待 / 模式','当前 SQL（点击查看完整批次）'])row.append(node('th',h));head.append(row);table.append(head);const body=node('tbody');for(const p of g.processes.slice(0,500)){const tr=node('tr');tr.dataset.process=p.id;tr.tabIndex=0;tr.onclick=()=>inspect('process',p.id);tr.onkeydown=e=>{if(e.key==='Enter')inspect('process',p.id);};for(const value of [`${p.attrs.spid||'未知'} / ${p.attrs.ecid||'—'}`,p.victim?'是':'否',`${p.attrs.loginname||'—'} / ${p.attrs.hostname||'—'}`,`${p.attrs.transactionname||'—'} / ${p.attrs.isolationlevel||'—'}`,`${p.attrs.waittime||'—'} ms / ${p.attrs.lockMode||'—'}`])tr.append(node('td',value));const wait=waitView(p,waitResources.get(p.id));if(wait){const label=node('small',wait,'wait-resource');label.title=p.attrs.waitresource||'';tr.lastChild.append(label);}const sql=node('td');sql.append(node('code',(p.frames[0]?.sql||p.input||'未捕获 SQL').slice(0,150)));tr.append(sql);body.append(tr);}table.append(body);$('processes').replaceChildren(table);if(g.processes.length>500)$('processes').prepend(node('p','会话表仅显示前 500 项；完整记录请查看 XML。','empty'));}
function transform(){const v=$('viewport');if(v)v.setAttribute('transform',`translate(${pan.x} ${pan.y}) translate(${viewWidth/2} ${viewHeight/2}) scale(${scale}) translate(${-viewWidth/2} ${-viewHeight/2})`);}
function zoom(factor){scale=Math.max(.3,Math.min(12,scale*factor));transform();}
function download(name,content,type){const url=URL.createObjectURL(new Blob([content],{type})),a=node('a');a.href=url;a.download=name;document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(url),1000);}
function credentialDisplay(){ $('remember').checked=savedToken;$('token').placeholder=savedToken?'已保存；留空自动使用':'填写一次，可记住';$('token-state').textContent=vaultSupported?(savedToken?'已保存到本插件钥匙串':'连接读取成功后保存；与 Agent 插件分别存储'):'系统凭据存储不可用，仍可手动填写';controls();}
async function tokenStatus(){const endpoint=endpointValue();try{const r=await call('token/status',{token:''});if(endpoint!==target().endpoint)return;vaultSupported=r.supported;savedToken=r.saved;}catch{if(endpoint!==target().endpoint)return;vaultSupported=false;savedToken=false;}credentialDisplay();}
async function forget(){try{await call('token/delete',{token:''});savedToken=false;$('token').value='';credentialDisplay();if(!importLabel)clear();notice('已清除当前 MCP 地址的保存令牌。不会删除 Agent 插件的令牌。');}catch(e){$('remember').checked=savedToken;throw e;}}
async function connections(){if(!host?.capabilities?.connectionsApi)throw Error('宿主没有提供连接列表 API');const old=$('connection').value,items=await host.getConnections();$('connection').replaceChildren(new Option('选择 SQL Server 连接',''));for(const c of items)if(/sqlserver|sql server|mssql/i.test([c.dbType,c.dialect].join(' ')))$('connection').add(new Option(c.name,c.id));$('connection').value=old;}
async function onlineTarget(){
 if(!$('connection').value)throw Error('请选择 SQL Server 连接');if(updateEndpoint())await tokenStatus();const endpoint=endpointValue(),allowPrivateHTTP=privateHTTP(endpoint)&&consentedEndpoint===endpoint&&$('allow-private-http').checked;if(privateHTTP(endpoint)&&!allowPrivateHTTP)throw Error('确认此 DBX 地址可信后，请勾选「允许此地址使用内网 HTTP」');
 return {...target(),allowPrivateHTTP};
}
async function saveOnlinePreferences(){
 if(host.capabilities?.storage)await host.storage.set('deadlock-settings',{...target(),resolveNames:$('resolve-names').checked});if(vaultSupported&&$('remember').checked&&$('token').value){try{await call('token/save');savedToken=true;$('token').value='';credentialDisplay();}catch{return false;}}
 return true;
}
async function readRecords(rawOnly){const selectedTarget=await onlineTarget();clear();const resolveNames=$('resolve-names').checked;notice(resolveNames&&!rawOnly?'正在查询 system_health 并只读解析资源名称…':'正在只读查询 system_health…');const r=await call('read',{target:selectedTarget,source:$('source').value,limit:Number($('limit').value),legacyXML:$('legacy').checked,rawOnly,resolveNames:resolveNames&&!rawOnly});await setRecords(r);if(!await saveOnlinePreferences()){notice('读取成功，但 Token 未保存；请检查系统钥匙串授权。',true);return;}notice(rawOnly?'已获取原始捕获文本，尚未解析。请在下方导出；文件可能含敏感 SQL。':`读取完成：当前窗口 ${graphs.length} 条死锁。${graphs.some(g=>g.repaired)?'已使用兼容修补副本，请核对原文与记录。':''}${r.truncated?'结果不完整，请留意提示。':'历史可能已被覆盖。'}`);}
$('load').onclick=()=>run(()=>readRecords(false));$('raw-load').onclick=()=>run(()=>readRecords(true));
$('clear-results').onclick=()=>run(async()=>{const id=activeSnapshot;clear();if(id)await call('data/release',{snapshotId:id,token:''});notice('已清除当前结果及其内存快照。粘贴框中的文字可另行手动清空。');});
$('connections').onclick=()=>run(connections);$('forget').onclick=()=>run(forget);$('remember').onchange=()=>{if(!$('remember').checked&&savedToken)run(forget);};
async function readXMLFile(file){const bytes=new Uint8Array(await file.arrayBuffer());let encoding='utf-8';if((bytes[0]===255&&bytes[1]===254)||(bytes[0]===60&&bytes[1]===0))encoding='utf-16le';else if((bytes[0]===254&&bytes[1]===255)||(bytes[0]===0&&bytes[1]===60))encoding='utf-16be';try{return new TextDecoder(encoding,{fatal:true}).decode(bytes);}catch{throw Error('文件编码无效；请保存为 UTF-8 或带 BOM 的 UTF-16 XML');}}
async function importXMLText(text,label,legacy){if(!text.trim())throw Error('请先粘贴或选择 XML 文本');const bytes=new TextEncoder().encode(text);if(bytes.length>8*1024*1024)throw Error('解码后的 XML 文本最多 8 MiB；未截断，请分开导入');clear();notice('正在本地解析 '+label+'…');const r=await parseText(text,bytes,legacy);importLabel=label;await setRecords(r);$('instance').textContent=label+' · 未联系数据库';notice(`导入完成：${graphs.length} 条死锁。${r.paged?'完整内容按需分块加载。':''}文本未写入偏好设置。${graphs.some(g=>g.resources.some(r=>r.kind==='keylock'&&!r.attrs.objectname))?'对未命名锁资源，可点「从原实例补查名称」。':''}`);}
$('import').onclick=()=>$('file').click();$('file').onchange=()=>run(async()=>{const file=$('file').files[0];if(!file)return;try{if(file.size>16*1024*1024)throw Error('原始文件最多16 MiB，解码文本最多8 MiB');await importXMLText(await readXMLFile(file),'文件导入',$('legacy').checked);}finally{$('file').value='';}});
$('paste-open').onclick=()=>{$('paste-legacy').checked=$('legacy').checked;$('paste-progress').textContent='不会自动读取剪贴板，也不会保存到偏好设置。';$('paste-dialog').showModal();$('paste-text').focus();};$('paste-close').onclick=()=>$('paste-dialog').close();$('paste-clear').onclick=()=>{$('paste-text').value='';$('paste-progress').textContent='已清空文本。';$('paste-text').focus();};
$('paste-text').oninput=()=>{if(!busy)$('paste-progress').textContent='内容已更改，请点击解析；不会联系数据库。';};
$('paste-form').onsubmit=ev=>{ev.preventDefault();return run(async()=>{await importXMLText($('paste-text').value,'文本粘贴',$('paste-legacy').checked);$('paste-dialog').close();});};
function matchesLookup(g,q){
 if(!g.importLookupWarnings)return false;
 return g.resources.some(r=>lookupLabel(r.resolved).toLowerCase().includes(q))||g.processes.some(p=>lookupLabel(p.waitResolved).toLowerCase().includes(q));
}
function resetImportedLookup(){
 if(!importLabel){clear();return;}
 for(const g of graphs)if(g.importLookupWarnings){
  delete g.importLookupWarnings;delete g.catalogNote;
  for(const p of g.processes)delete p.waitResolved;
  for(const r of g.resources)delete r.resolved;
 }
 if(selected)renderSelected(selected);
 $('instance').textContent=importLabel+' · 未关联数据库';
}
function importLookupPayload(g){
 const processIndex=new Map(g.processes.map((p,i)=>[p.id,i]));
 const resourceIndex=new Map(g.resources.map((r,i)=>[r.id,i]));
 const waiters=[];
 for(const e of g.edges)if(e.kind==='waiter'&&processIndex.has(e.process)&&resourceIndex.has(e.resource)){
  if(waiters.length>=4096)throw Error('导入图补查最多支持 4096 条等待关系');
  waiters.push([processIndex.get(e.process),resourceIndex.get(e.resource)]);
 }
 return {waits:g.processes.map(p=>p.attrs.waitresource||''),resources:g.resources.map(r=>({
  kind:r.kind,databaseId:r.attrs.dbid||'',hobtId:r.attrs.hobtid||'',objectId:r.attrs.objid||''
 })),waiters};
}
let pendingImportLookup=null;
async function openImportCatalog(){
 if(!importLabel||!selected)return;
 if(selected.processes.length+selected.resources.length>256)throw Error('导入图补查最多支持 256 个总节点，原图不受影响');
 const t=await onlineTarget();
 const label=$('connection').selectedOptions[0]?.textContent||t.connectionId;
 pendingImportLookup={t,graph:selected};
 $('catalog-target').textContent='所选连接：'+label+' · MCP：'+t.endpoint;
 $('catalog-dialog').showModal();
}
async function lookupImportCatalog(pending){
 if(!pending||pending.graph!==selected||pending.t.connectionId!==target().connectionId||pending.t.endpoint!==endpointValue()||!importLabel)throw Error('连接或记录已改变，请重新确认');
 const g=selected,t=await onlineTarget();
 notice('正在只读查询所选实例的库、表和索引名称…');
 const r=await call('catalog/import',{target:t,confirmSource:true,importLookup:importLookupPayload(g)});
 if(g!==selected||!importLabel)throw Error('记录已改变，未应用补查结果');
 if(!Array.isArray(r.waits)||!Array.isArray(r.resources)||r.waits.length!==g.processes.length||r.resources.length!==g.resources.length)throw Error('补查结果与当前死锁图不匹配');
 g.catalogNote=r.catalogNote;
 g.importLookupWarnings=r.warnings||[];
 g.processes.forEach((p,i)=>{p.waitResolved=r.waits[i];});
 g.resources.forEach((item,i)=>{item.resolved=r.resources[i];});
 renderSelected(g);
 $('instance').textContent=importLabel+' · 补查实例 '+r.serverName;
 const count=r.resources.filter(n=>currentObject(n)).length;
 const saved=await saveOnlinePreferences();
 notice(`已补查 ${r.serverName}：${count}/${g.resources.length} 个锁资源匹配到对象。原始 XML 未修改。${saved?'':'Token 未保存，请检查系统钥匙串授权。'}`,count===0||!saved);
}
$('catalog-import').onclick=()=>run(openImportCatalog);
$('catalog-dialog').oncancel=()=>{pendingImportLookup=null;};
$('catalog-cancel').onclick=()=>{pendingImportLookup=null;$('catalog-dialog').close();};
$('catalog-form').onsubmit=ev=>{ev.preventDefault();const pending=pendingImportLookup;pendingImportLookup=null;$('catalog-dialog').close();return run(()=>lookupImportCatalog(pending));};
$('search').oninput=()=>{clearTimeout(searchTimer);const ticket=++searchTicket;searchMatches=null;if(!activeSnapshot||!$('search').value){drawEvents();return;}const id=activeSnapshot,query=$('search').value;searchTimer=setTimeout(()=>call('data/search',{snapshotId:id,query,token:''}).then(ids=>{if(ticket===searchTicket&&id===activeSnapshot){searchMatches=new Set(ids);drawEvents();}}).catch(e=>{if(ticket===searchTicket)notice(e.message,true);}),180);};for(const id of ['source','limit','legacy'])$(id).onchange=()=>{if(!importLabel)clear();notice('设置将在下次读取或导入时生效；没有自动查询数据库。');};
$('connection').onchange=()=>{resetImportedLookup();notice(importLabel?'连接已改变，保留导入图。请仅从生成 XML 的原实例补查。':'连接已改变，请重新读取；没有自动查询数据库。');};
$('token').oninput=()=>{if(!importLabel)clear();notice(importLabel?'令牌已更新，导入图仍保留。':'令牌已改变，请重新读取。');};
$('endpoint').oninput=()=>{if(updateEndpoint()){resetImportedLookup();notice('MCP 地址已改变，请使用新地址对应的令牌。');}};
$('endpoint').onchange=()=>{$('endpoint').oninput();return tokenStatus();};
$('allow-private-http').onchange=()=>{consentedEndpoint=$('allow-private-http').checked&&privateHTTP(endpointValue())?endpointValue():'';};
$('resolve-names').onchange=()=>notice('名称解析设置将在下次读取时生效；不会自动查询数据库。');
$('xdl').onclick=()=>{if(selected)download('deadlock-'+selected.id+(selected.repaired?'.compat':'')+'.xdl','<?xml version="1.0" encoding="utf-8"?>\n<deadlock-list>'+selected.xml+'</deadlock-list>','application/xml');};
$('svg-export').onclick=()=>{if(!selected)return;const copy=$('graph').cloneNode(true);copy.removeAttribute('hidden');copy.setAttribute('width',viewWidth);copy.setAttribute('height',viewHeight);copy.querySelector('#viewport')?.removeAttribute('transform');for(const n of copy.querySelectorAll('.dim,.selected'))n.classList.remove('dim','selected');download('deadlock-'+selected.id+(selected.repaired?'.compat':'')+'.svg',new XMLSerializer().serializeToString(copy),'image/svg+xml');};
$('xml-toggle').onclick=()=>{const show=$('raw').hidden;$('raw').hidden=!show;document.querySelector('.graph-layout').hidden=show;$('xml-toggle').textContent=show?'返回关系图':(selected?.repaired?'查看兼容 XML':'查看 XML');};$('zoom-in').onclick=()=>zoom(1.3);$('zoom-out').onclick=()=>zoom(1/1.3);$('fit').onclick=()=>{scale=1;pan={x:0,y:0};transform();};
$('graph').onpointerdown=e=>{if(e.target.closest('.node'))return;const matrix=$('graph').getScreenCTM();if(!matrix)return;const point=new DOMPoint(e.clientX,e.clientY).matrixTransform(matrix.inverse());drag={id:e.pointerId,x:point.x,y:point.y,pan:{...pan}};$('graph').setPointerCapture(e.pointerId);};$('graph').onpointermove=e=>{if(!drag||drag.id!==e.pointerId)return;const matrix=$('graph').getScreenCTM();if(!matrix)return;const p=new DOMPoint(e.clientX,e.clientY).matrixTransform(matrix.inverse());pan={x:drag.pan.x+p.x-drag.x,y:drag.pan.y+p.y-drag.y};transform();};$('graph').onpointerup=$('graph').onpointercancel=()=>{drag=null;};

function renderEvidence(){const sel=$('evidence-select');sel.replaceChildren();for(const e of captures)sel.add(new Option(e.source+' · '+e.id.slice(0,12),e.id));if(captures.length)sel.value=captures[0].id;$('evidence-card').hidden=!captures.length;showEvidence();}
function showEvidence(){const e=captures.find(e=>e.id===$('evidence-select').value);if(!e)return;if(e.lazy)$('evidence-card').querySelector('details').open=false;$('original-xml').textContent=e.lazy?'原文尚未加载。展开此区域或点击导出时，将完整分块读取，不截断。':e.originalXml;const patches=e.patches||[];$('patch-summary').textContent='原始捕获文本 SHA-256（UTF-8）：'+e.id+'\n'+(e.lazy?`原文 ${e.originalBytes} 字节，${e.patchCount} 条修补记录；尚未加载。`:patches.length?patches.map((p,i)=>`${i+1}. UTF-8 偏移 ${p.offset}: ${p.reason}\n   ${JSON.stringify(p.before)} → ${JSON.stringify(p.after)}`).join('\n'):'未解析、未修补。');}
$('evidence-select').onchange=showEvidence;
$('original-export').onclick=()=>run(async()=>{const e=await ensureEvidence();if(e)download('deadlock-'+e.id.slice(0,20)+'.original.xml',e.originalXml,'text/plain;charset=utf-8');});
$('patch-export').onclick=()=>run(async()=>{const e=await ensureEvidence();if(e)download('deadlock-'+e.id.slice(0,20)+'.patches.json',JSON.stringify({originalUtf8SHA256:e.id,source:e.source,offsetUnit:'UTF-8 bytes of captured text',patches:e.patches||[]},null,2),'application/json');});
$('evidence-card').querySelector('details').ontoggle=()=>{if($('evidence-card').querySelector('details').open)run(ensureEvidence);};
function bytes64(bytes){let text='';for(let i=0;i<bytes.length;i+=8192)text+=String.fromCharCode(...bytes.subarray(i,i+8192));return btoa(text);}
function from64(text){const raw=atob(text),out=new Uint8Array(raw.length);for(let i=0;i<raw.length;i++)out[i]=raw.charCodeAt(i);return out;}
async function hashBytes(bytes){if(!globalThis.crypto?.subtle)return '';const hash=new Uint8Array(await globalThis.crypto.subtle.digest('SHA-256',bytes));return [...hash].map(b=>b.toString(16).padStart(2,'0')).join('');}
async function loadDataset(kind,id){const snapshotId=activeSnapshot,version=epoch;if(!snapshotId)throw Error('当前没有可用快照，请重新读取');let offset=0,total=null,digest='',parts=[];while(total===null||offset<total){const r=await call('data/chunk',{snapshotId,kind,id,offset,token:''});if(version!==epoch||snapshotId!==activeSnapshot)throw Error('选择已改变，已丢弃过时数据');if(r.snapshotId!==snapshotId||r.kind!==kind||r.id!==id||r.offset!==offset||!Number.isInteger(r.total)||r.total<1||r.total>64*1024*1024||!/^[a-f0-9]{64}$/.test(r.sha256))throw Error('分块响应形状无效，未使用部分数据');if(total===null){total=r.total;digest=r.sha256;}else if(total!==r.total||digest!==r.sha256)throw Error('分块元数据改变，未使用部分数据');const data=from64(r.data);if(data.length!==Math.min(65536,total-offset))throw Error('分块长度不匹配，未使用部分数据');parts.push(data);offset+=data.length;}
const bytes=new Uint8Array(total);let at=0;for(const p of parts){bytes.set(p,at);at+=p.length;}const hash=await hashBytes(bytes);if(hash&&hash!==digest)throw Error('分块 SHA-256 校验失败');if(version!==epoch||snapshotId!==activeSnapshot)throw Error('选择已改变');const value=JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(bytes));if(value.id!==id)throw Error('数据 ID 不一致');return value;}
async function select(g){if(g.lazy){const full=await loadDataset('graph',g.id),index=graphs.indexOf(g);if(index<0)throw Error('列表已改变');graphs[index]=full;g=full;}renderSelected(g);}
async function ensureEvidence(){let e=captures.find(e=>e.id===$('evidence-select').value);if(!e)return null;if(e.lazy){const full=await loadDataset('evidence',e.id),index=captures.indexOf(e);if(index<0)throw Error('捕获选择已改变');captures[index]=full;e=full;}showEvidence();return e;}
async function parseText(text,bytes,legacy){if(bytes.length<=256*1024)return call('parse',{xml:text,legacyXML:legacy,token:''});let uploadId='',finished=false;try{const begin=await call('upload/start',{total:bytes.length,sha256:await hashBytes(bytes),token:''});uploadId=begin.uploadId;if(begin.chunkBytes!==65536||!uploadId)throw Error('上传参数无效');for(let offset=0;offset<bytes.length;offset+=65536){const chunk=bytes.subarray(offset,Math.min(offset+65536,bytes.length)),r=await call('upload/chunk',{uploadId,offset,data:bytes64(chunk),token:''});if(r.received!==offset+chunk.length||r.total!==bytes.length)throw Error('上传字节数不一致');const progress=`本地接收 XML：${Math.round(r.received/bytes.length*100)}%（不联系数据库）`;$('paste-progress').textContent=progress;notice(progress);}const result=await call('upload/finish',{uploadId,legacyXML:legacy,token:''});finished=true;return result;}finally{if(uploadId&&!finished)await call('upload/cancel',{uploadId,token:''}).catch(()=>{});}}

async function boot(){if(!host){notice('请在 DBX 工作台打开本插件；演示请使用 demo.html。',true);controls();return;}try{await host.ready;$('runtime').textContent=window.__DEADLOCK_DEMO?'模拟数据 · 不连接数据库':'DBX 工作台 · 只读';await connections();if(host.capabilities?.storage){const p=await host.storage.get('deadlock-settings');if(p){$('endpoint').value=p.endpoint||$('endpoint').value;$('connection').value=p.connectionId||'';$('resolve-names').checked=p.resolveNames!==false;}}const context=host.context||{};if(context.connectionId||context.id)$('connection').value=context.connectionId||context.id;credentialEndpoint=endpointValue();updateEndpoint();await tokenStatus();if(window.__DEADLOCK_DEMO){await setRecords(window.__DEMO_DATA);notice('演示：来自合成 XDL 和模拟目录。不连接数据库或系统钥匙串。');}}catch(e){notice(e.message,true);}controls();}
boot();
