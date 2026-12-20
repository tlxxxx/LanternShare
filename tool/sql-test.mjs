// Run from the project root. PGlite runs PostgreSQL locally in memory.
// No user data, project or cloud credentials are needed for this test.
import { PGlite } from '@electric-sql/pglite'
import { readFile } from 'node:fs/promises'
import { strict as assert } from 'node:assert'
import { createServer } from 'node:http'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
const db = new PGlite()
const sql = await readFile('supabase/setup.sql', 'utf8')
await db.exec('create role anon; create role authenticated;')
await db.exec(sql)
await db.exec(sql)
const query = async (text,args=[]) => (await db.query(text,args)).rows[0].value
const poll = (route,proof)=>query('select public.lantern_poll($1,$2) as value',[route,proof])
const post = (route,message)=>query('select public.lantern_post($1,$2::jsonb) as value',[route,JSON.stringify(message)])
const id='Z'.repeat(16), route='lantern-v1-'+id.toLowerCase(), proof='b'.repeat(64)
const msg={Version:'lantern/1', Key:'a'.repeat(24), To:id, From:'B'.repeat(16), Name:'测试设备', Pub:'a'.repeat(43), Signature:'a'.repeat(86),Temp:false,Answer:false,Time:Date.now(),SDP:'v=0\r\n'}
await db.exec('set role anon')
await assert.rejects(db.query('select * from lantern_private.leases'))
await assert.rejects(poll('not-a-route',proof))
assert.equal(await post(route,msg),false)
assert.deepEqual(await poll(route,proof),{Taken:false,Messages:[]})
assert.equal(await post(route,{...msg,Name:'a'.repeat(300)}),false)
assert.equal(await post(route,{...msg,files:['fixture.bin']}),false)
assert.equal(await post(route,{...msg,To:'B'.repeat(16)}),false)
assert.equal(await post(route,msg),true)
assert.equal(await post(route,msg),true)
assert.deepEqual(await poll(route,'c'.repeat(64)),{Taken:true,Messages:[]})
assert.deepEqual(await poll(route,proof),{Taken:false,Messages:[msg]})
assert.deepEqual((await poll(route,proof)).Messages,[])
await post(route,msg)
await db.exec("reset role; update lantern_private.leases set expires=now() - interval '2 seconds'; set role anon")
assert.deepEqual(await poll(route,'c'.repeat(64)),{Taken:false,Messages:[]})
console.log('RPC checks passed: idempotent setup, access denial, deduplication, bounds, ownership and expiration')
const server=createServer(async (req,res)=>{
 try{
  assert.equal(req.method,'POST')
  assert.equal(req.headers.apikey,'sb_publishable_only_for_local_sql_tests')
  let text=''
  for await (const chunk of req) {text+=chunk;assert(text.length<65536)}
  const q=JSON.parse(text)
  let reply
  if(req.url==='/rest/v1/rpc/lantern_poll') reply=await poll(q.route,q.proof)
  else if(req.url==='/rest/v1/rpc/lantern_post') reply=await post(q.destination,q.message)
  else throw new Error('unexpected RPC')
  res.writeHead(200,{'Content-Type':'application/json'})
  res.end(JSON.stringify(reply))
 } catch(err){console.error(err.message);res.writeHead(400);res.end()}
})
server.listen(0,'127.0.0.1')
await once(server,'listening')
try {
 const go=spawn('go',['test','-count=1','-run','^TestHostedWAN$','-v','-timeout','150s','.'],{
  cwd:'engine',stdio:'inherit',windowsHide:true,
  env:{...process.env,LANTERN_POSTGREST_TEST:'http://127.0.0.1:'+server.address().port}
 })
 const [status]=await once(go,'exit')
 assert.equal(status,0)
} finally {
 server.close()
 await db.close()
}
