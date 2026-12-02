import {createHash} from 'node:crypto';
import {spawn,spawnSync} from 'node:child_process';
import {mkdtemp,readFile,writeFile,rm} from 'node:fs/promises';
import {createInterface} from 'node:readline';
import {createServer} from 'node:http';
import os from 'node:os';import path from 'node:path';import {fileURLToPath} from 'node:url';import assert from 'node:assert/strict';
const root=path.dirname(path.dirname(fileURLToPath(import.meta.url))),temp=await mkdtemp(path.join(os.tmpdir(),'deadlock-smoke-'));
const ids=['72057596000000000','72057596000000001'];
const xml=(await readFile(path.join(root,'backend/testdata/sample.xdl'),'utf8'))
 .replaceAll('720575940000001',ids[0]).replaceAll('720575940000002',ids[1])
 .replace('waitresource="KEY: 7:'+ids[0]+'"','waitresource="KEY: 7:'+ids[0]+' (a123b456c789)"')
 .replaceAll('currentdb="7"','currentdb="5"')
 .replace(' objectname="DemoDB.dbo.Orders" indexname="PK_Orders" hobtid="'+ids[0]+'"','');
let child,reads=0,requests=[],serverBroken=false,catalogMode='ok',expectedHoBT=ids;
const importXML=await readFile(path.join(root,'backend/testdata/legacy-unnamed-keys.xdl'),'utf8');
const event=`<event name="xml_deadlock_report" timestamp="2026-11-30T08:21:06Z"><data name="xml_report"><value>${xml}</value></data></event>`;
const brokenXML=xml.replace('</victim-list>',''),brokenEvent=event.replace(xml,brokenXML);
const server=createServer(async(req,res)=>{
 try{
  let body='';for await(const c of req)body+=c;
  const r=JSON.parse(body);let result={};
  if(r.method==='initialize')result={protocolVersion:'2025-11-25'};
  if(r.method==='tools/list')result={tools:[{name:'dbx_execute_batch'}]};
  if(r.method==='tools/call'){
   assert.equal(req.headers.authorization,'Bearer mock-secret');
   const a=r.params.arguments;
   assert.equal(a.connection_id,'mock');
   assert.equal(a.continue_on_error,false);assert.equal(a.use_transaction,false);assert.match(a.sql,/^SELECT /);
   requests.push(a);reads++;
   let columns,rows;
   if(a.sql.includes('FROM sys.databases')){
    assert.equal(a.database,'master');assert.match(a.sql,/d\.database_id IN \(7\)/);
    columns=['lookup_kind','database_id','database_name','has_access','server_name','login_name'];
    rows=[['context',null,null,null,'MOCK-SQL','demo'],['database',7,'DemoDB',catalogMode==='denied'?0:1,'MOCK-SQL','demo']];
   }else if(a.sql.includes('FROM sys.partitions')||a.sql.includes('FROM sys.objects AS o')){
    assert.equal(a.database,'DemoDB');
    assert(!a.sql.includes('DemoDB'));
    const usesHoBT=a.sql.includes('FROM sys.partitions');
    if(usesHoBT){
     assert.match(a.sql,/i\.object_id=p\.object_id AND i\.index_id=p\.index_id/);
     for(const id of expectedHoBT)assert(a.sql.includes(`CONVERT(bigint,N'${id}')`));
     assert.match(a.sql,/CONVERT\(varchar\(32\),p\.hobt_id\)/);
    }
    const context=catalogMode==='wrong-db'?[1,'master','MOCK-SQL','demo']:[7,'DemoDB','MOCK-SQL','demo'];
    columns=['lookup_kind','hobt_id','object_id','schema_name','object_name','object_type','index_id','index_name','index_type','partition_number','database_id','database_name','server_name','login_name'];
    rows=[['context',...Array(9).fill(null),...context]];
    if(usesHoBT){
     if(catalogMode!=='missing')rows.push(['hobt',expectedHoBT[0],43123451,'sales',catalogMode==='invalid-metadata'?null:'Orders','USER_TABLE',1,'PK_Orders','CLUSTERED',2,...context]);
     rows.push(['hobt',expectedHoBT[1],1034567890,'dbo','WarehouseInventory','USER_TABLE',catalogMode==='partial'?null:0,null,'HEAP',1,...context]);
     if(catalogMode==='duplicate')rows.push(rows[1]);
    }
    if(a.sql.includes('FROM sys.objects AS o')){
     assert.match(a.sql,/o\.object_id IN \(2012345678\)/);
     rows.push(['object',null,2012345678,'dbo','ExampleJobs','USER_TABLE',null,null,null,null,...context]);
    }
   }else if(a.sql.includes('SERVERPROPERTY')){
    assert.equal(a.database,'master');
    columns=['server_name','product_version','edition','database_name','login_name'];rows=[['MOCK-SQL','10.50.1600.1','Developer','master','demo']];
   }else{
    assert.equal(a.database,'master');assert.match(a.sql,/sys.dm_xe_sessions/);
    columns=['session_name','target_name','target_data'];rows=[['system_health','ring_buffer',`<RingBufferTarget truncated="0">${serverBroken?brokenEvent:event}</RingBufferTarget>`]];
   }
   result={isError:false,structuredContent:{results:[{columns,rows,error_message:rows[0][0]}]}};
  }
  res.writeHead(200,{'content-type':'application/json'});res.end(JSON.stringify({jsonrpc:'2.0',id:r.id,result}));
 }catch(e){res.writeHead(500);res.end(String(e));}
});

try{
 const binaryIndex=process.argv.indexOf('--binary'),binary=binaryIndex>=0?process.argv[binaryIndex+1]:path.join(temp,'sidecar');if(binaryIndex<0)assert.equal(spawnSync('go',['build','-o',binary,'.'],{cwd:path.join(root,'backend'),env:{...process.env,GOCACHE:process.env.GOCACHE||path.join(os.tmpdir(),'deadlock-go-cache')},stdio:'inherit'}).status,0);
 child=spawn(binary,[],{stdio:['pipe','pipe','inherit']});let seq=0;const pending=new Map();createInterface({input:child.stdout}).on('line',line=>{const r=JSON.parse(line),p=pending.get(r.id);if(p){clearTimeout(p.timer);pending.delete(r.id);r.error?p.reject(Error(r.error.message)):p.resolve(r.result);}});
 function call(method,params){return new Promise((resolve,reject)=>{const id=++seq,timer=setTimeout(()=>{pending.delete(id);reject(Error('RPC timeout'));},15000);pending.set(id,{resolve,reject,timer});child.stdin.write(JSON.stringify({jsonrpc:'2.0',id,method,params})+'\n');});}
 const id='io.github.fathermrsing.sql-deadlock';const init=await call('plugin/initialize',{host:{protocolVersions:[1],hostApiVersion:'1.4.0',dbxVersion:'0.6.70'},plugin:{id,version:'0.1.7'},permissions:['host.events']});assert.equal(init.plugin.id,id);
 const parsed=await call('deadlock/parse',{xml});assert.equal(parsed.graphs.length,1);assert.equal(parsed.graphs[0].edges.length,4);assert.equal(reads,0);await assert.rejects(call('deadlock/parse',{xml:brokenXML}),/victim-list/);const repaired=await call('deadlock/parse',{xml:brokenXML,legacyXML:true});assert.equal(repaired.graphs[0].repaired,true);assert.equal(repaired.graphs[0].edges.length,4);assert.equal(repaired.evidence[0].originalXml,brokenXML);assert.equal(repaired.evidence[0].id,createHash('sha256').update(brokenXML).digest('hex'));const fixtureIndex=process.argv.indexOf('--legacy-fixture');if(fixtureIndex>=0)await writeFile(process.argv[fixtureIndex+1],JSON.stringify(repaired));
 const roundtrip=await call('deadlock/parse',{xml:parsed.graphs[0].xml});assert.equal(roundtrip.graphs[0].processes[0].victim,true);
 await assert.rejects(call('deadlock/parse',{xml:'<!DOCTYPE a><deadlock/>'}),/DTD/);
 await assert.rejects(call('deadlock/execute',{sql:'KILL 57'}),/Method not found|method/i);
 await new Promise(r=>server.listen(0,'127.0.0.1',r));const result=await call('deadlock/read',{target:{connectionId:'mock',endpoint:`http://127.0.0.1:${server.address().port}/mcp`},token:'mock-secret',source:'ring',limit:50});assert.equal(result.graphs.length,1);assert.equal(reads,2);assert.equal(result.identity.server_name,'MOCK-SQL');
 const args={target:{connectionId:'mock',endpoint:`http://127.0.0.1:${server.address().port}/mcp`},token:'mock-secret',source:'ring',limit:50};
 const resolve=()=>call('deadlock/read',{...args,resolveNames:true});
 const named=await resolve(),g=named.graphs[0],p=g.processes,r=g.resources;
 assert.equal(reads,6);
 assert.equal(requests.filter(a=>a.sql.includes('FROM sys.partitions')).length,1);
 assert.deepEqual(named.evidence,result.evidence);
 assert.equal(g.xml,result.graphs[0].xml);
 assert.deepEqual(g.resources.map(r=>r.attrs),result.graphs[0].resources.map(r=>r.attrs));
 assert.equal(p[0].waitResolved.hobtId,ids[0]);assert.equal(p[1].waitResolved.hobtId,ids[1]);
 assert.equal(r[0].resolved.objectId,'43123451','numeric object_id must be kept as an exact decimal string');
 assert.equal(r[0].resolved.databaseName,'DemoDB');assert.equal(r[0].resolved.schemaName,'sales');assert.equal(r[0].resolved.objectName,'Orders');assert.equal(r[0].resolved.indexName,'PK_Orders');assert.equal(r[0].resolved.partition,2);assert.equal(r[0].resolved.status,'resolved');
 assert.equal(r[1].resolved.indexId,0);assert.equal(r[1].attrs.objectname,'DemoDB.dbo.Inventory');
 for(const [mode,status,expected]of [['wrong-db','query_failed',4],['missing','not_found',4],['denied','no_access',3],['duplicate','ambiguous',4],['invalid-metadata','invalid_metadata',4],['partial','resolved',4]]){
  catalogMode=mode;const before=reads,response=await resolve(),graph=response.graphs[0];
  assert.equal(reads-before,expected);assert.equal(graph.edges.length,4);assert.equal(graph.xml,g.xml);assert.equal(graph.resources[0].resolved.status,status);
  if(mode==='partial'){assert.equal(graph.resources[1].resolved.status,'partial');assert.equal(graph.resources[1].resolved.indexId,-1);}
  if(mode==='wrong-db')assert.equal(graph.resources[0].resolved.objectName,undefined);
 }
 const beforeOffline=reads;
 assert(!('resolved' in (await call('deadlock/parse',{xml,resolveNames:true})).graphs[0].resources[0]));
 assert.equal(reads,beforeOffline);
 catalogMode='ok';
 if(process.argv.includes('--demo'))await writeFile(path.join(root,'ui/demo-data.js'),'window.__DEMO_DATA='+JSON.stringify({...named,identity:undefined,graphs:named.graphs.map(g=>({...g,source:'合成演示 · 模拟目录'}))})+';\n');
 const namedFixtureIndex=process.argv.indexOf('--catalog-fixture');if(namedFixtureIndex>=0)await writeFile(process.argv[namedFixtureIndex+1],JSON.stringify({named,offline:parsed}));
 serverBroken=true;await assert.rejects(call('deadlock/read',args),/victim-list/);const legacy=await call('deadlock/read',{...args,legacyXML:true});assert.equal(legacy.graphs[0].repaired,true);assert.equal(legacy.evidence[0].originalXml,`<RingBufferTarget truncated="0">${brokenEvent}</RingBufferTarget>`);const preRaw=reads;const rawOnly=await call('deadlock/read',{...args,rawOnly:true,resolveNames:true});assert.equal(reads-preRaw,2);assert.equal(rawOnly.rawOnly,true);assert.equal(rawOnly.graphs.length,0);assert.equal(rawOnly.evidence[0].originalXml,legacy.evidence[0].originalXml);
 // Exact reported legacy shape and both HoBT IDs, without private SQL/session data.
 const preImport=reads;
 await assert.rejects(call('deadlock/parse',{xml:importXML}),/victim-list/);
 const imported=await call('deadlock/parse',{xml:importXML,legacyXML:true});
 const ig=imported.graphs[0];
 assert.equal(ig.edges.length,4);assert.equal(ig.repaired,true);assert.equal(imported.evidence[0].patches.length,2);
 assert.equal(imported.evidence[0].originalXml,importXML);assert.equal(imported.evidence[0].id,createHash('sha256').update(importXML).digest('hex'));
 assert(ig.resources.every(n=>n.attrs.objectname===''&&n.attrs.indexname===''&&n.resolved===undefined));
 const importLookup={waits:ig.processes.map(p=>p.attrs.waitresource),resources:ig.resources.map(r=>({kind:r.kind,databaseId:r.attrs.dbid,hobtId:r.attrs.hobtid})),waiters:[[0,0],[1,1]]};
 await assert.rejects(call('deadlock/catalog/import',{...args,importLookup}),/请确认/);
 await assert.rejects(call('deadlock/catalog/import',{...args,confirmSource:true,importLookup:{waits:[],resources:[],waiters:[[1]]}}),/两个节点索引/);
 await assert.rejects(call('deadlock/catalog/import',{...args,confirmSource:true,importLookup:{...importLookup,waiters:[[0,99]]}}),/不存在/);
 await assert.rejects(call('deadlock/catalog/import',{...args,confirmSource:true,importLookup:{waits:['KEY: 7:INVALID'],resources:[],waiters:[]}}),/没有可补查/);
 assert.equal(reads,preImport);
 expectedHoBT=ig.resources.map(r=>r.attrs.hobtid);
 assert.deepEqual(expectedHoBT,['72057596000000000','72057596000032768']);
 const preManual=requests.length;
 const namedImport=await call('deadlock/catalog/import',{...args,confirmSource:true,importLookup});
 assert.equal(namedImport.serverName,'MOCK-SQL');
 assert(namedImport.catalogNote.includes('补查实例：MOCK-SQL'));assert.equal(namedImport.resources[0].objectName,'Orders');assert.equal(namedImport.resources[1].objectName,'WarehouseInventory');
 assert.equal(namedImport.resources[0].indexName,'PK_Orders');
 assert.equal(namedImport.waits[0].hobtId,expectedHoBT[0]);assert.equal(namedImport.waits[1].hobtId,expectedHoBT[1]);
 assert.deepEqual(new Set(requests.slice(preManual).map(q=>q.sql.includes('FROM sys.partitions')?'partition':q.sql.includes('FROM sys.databases')?'database':q.sql.includes('SERVERPROPERTY')?'identity':'other')),new Set(['identity','database','partition']));
 assert.equal(requests.length-preManual,3);assert(requests.slice(preManual).every(q=>!q.sql.includes('synthetic')&&!q.sql.includes('<deadlock')));
 catalogMode='wrong-db';
 const wrongContext=await call('deadlock/catalog/import',{...args,confirmSource:true,importLookup});
 assert(wrongContext.resources.every(r=>r.status==='query_failed'&&r.objectName===undefined));
 catalogMode='ok';
 const namedMixed=await call('deadlock/catalog/import',{...args,confirmSource:true,importLookup:{...importLookup,
  resources:[...importLookup.resources,{kind:'objectlock',databaseId:'7',objectId:'2012345678'}]}});
 assert.equal(namedMixed.resources[1].objectId,'1034567890');
 assert.equal(namedMixed.resources[2].objectId,'2012345678');assert.equal(namedMixed.resources[2].objectName,'ExampleJobs');
 assert.equal(namedMixed.resources[2].status,'resolved');
 const importFixtureIndex=process.argv.indexOf('--import-fixture');if(importFixtureIndex>=0)await writeFile(process.argv[importFixtureIndex+1],JSON.stringify({imported,namedImport}));
 console.log('PASS: two unnamed legacy KEY locks; repair only offline, exact HoBT strings, mandatory confirmation, three catalog-only SELECTs and context validation.');
 const exited=new Promise((resolve,reject)=>child.on('exit',c=>c===0?resolve():reject(Error('exit '+c))));child.stdin.end();await exited;child=null;
 console.log('PASS: JSONL initialize → offline XDL parse (zero database requests) → roundtrip → DTD rejection → no execute method → mock legacy MCP read → graph with 4 lock edges. Explicit legacy repair and raw-only capture preserve original text. Catalog names: exact 64-bit HoBT IDs, batched lookup, context/access/ambiguity checks, unchanged XML, no offline lookup. No real database/Keychain accessed.');
}finally{if(child)child.kill();await new Promise(r=>server.close(r));await rm(temp,{recursive:true,force:true});}
