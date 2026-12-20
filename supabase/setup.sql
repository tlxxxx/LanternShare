-- 灯传 0.1 / Supabase 连接协商。仅在自己管理的专用项目中执行。
-- 使用客户端 publishable key 调用两个 RPC。请勿将 lantern_private 添加到公开 schema。
begin;
create schema if not exists lantern_private;
revoke all on schema lantern_private from public, anon, authenticated;

create table if not exists lantern_private.leases (
  route_id text primary key,
  proof_hash bytea not null,
  expires timestamptz not null
);
create index if not exists lantern_leases_expires on lantern_private.leases (expires);
create table if not exists lantern_private.offers (
  dest text references lantern_private.leases(route_id) on delete cascade,
  session_id text not null,
  is_answer boolean not null,
  envelope jsonb not null,
  sent_at timestamptz not null default statement_timestamp(),
  primary key (dest,session_id,is_answer)
);
alter table lantern_private.leases enable row level security;
alter table lantern_private.offers enable row level security;
revoke all on all tables in schema lantern_private from public, anon, authenticated;

-- Atomic registration and consumption. Expired addresses cannot inherit old offers.
create or replace function public.lantern_poll(route text, proof text)
returns jsonb language plpgsql security definer set search_path = ''
as $body$
declare
  now_at timestamptz := statement_timestamp();
  hashed bytea;
  body jsonb;
  old_hash bytea;
begin
  if route is null or route !~ '^lantern-v1-([a-z2-7]{16}|tmp[0-9a-f]{24})$'
     or proof is null or proof !~ '^[0-9a-f]{64}$' then
    raise exception 'Invalid registration' using errcode = '22023';
  end if;
  hashed := pg_catalog.sha256(pg_catalog.convert_to(proof,'UTF8'));
  delete from lantern_private.leases where expires <= now_at;
  select proof_hash into old_hash from lantern_private.leases
    where route_id=route for update;
  if not found then
    if (select count(*) from lantern_private.leases) >= 1024 then
      raise exception 'Too many active devices' using errcode='54000';
    end if;
    insert into lantern_private.leases(route_id,proof_hash,expires)
      values (route,hashed,now_at + interval '60 seconds')
      on conflict (route_id) do nothing;
    select proof_hash into old_hash from lantern_private.leases
      where route_id=route for update;
  end if;
  if old_hash is distinct from hashed then
    return pg_catalog.jsonb_build_object('Taken',true,'Messages','[]'::jsonb);
  end if;
  update lantern_private.leases set expires=now_at + interval '60 seconds'
    where route_id=route and expires < now_at + interval '40 seconds';
  with consumed as (
    delete from lantern_private.offers where dest=route returning envelope, sent_at
  )
  select coalesce(pg_catalog.jsonb_agg(envelope order by sent_at),'[]'::jsonb)
    into body from consumed where sent_at > now_at - interval '40 seconds';
  return pg_catalog.jsonb_build_object('Taken',false,'Messages',body);
end;
$body$;

-- Clients verify the Ed25519 signature and the WebRTC fingerprint themselves.
-- A mailbox entry alone never grants pairing, read access or auto-accept.
create or replace function public.lantern_post(destination text, message jsonb)
returns boolean language plpgsql security definer set search_path = ''
as $body$
declare
  now_at timestamptz := statement_timestamp();
begin
  if destination is null or destination !~ '^lantern-v1-([a-z2-7]{16}|tmp[0-9a-f]{24})$'
     or message is null or pg_catalog.jsonb_typeof(message) <> 'object'
     or pg_catalog.octet_length(message::text) > 45000
     or not (message ?& array['Version','Key','From','To','Pub','Name','SDP','Signature','Answer','Temp','Time'])
     or message - array['Version','Key','From','To','Pub','Name','SDP','Signature','Answer','Temp','Time'] <> '{}'::jsonb
     or (message->>'Version') is distinct from 'lantern/1'
     or destination is distinct from ('lantern-v1-' || pg_catalog.lower(message->>'To'))
     or coalesce(message->>'From','') !~ '^[A-Z2-7]{16}$'
     or coalesce(message->>'Key','') !~ '^[0-9a-f]{24}$'
     or coalesce(message->>'Signature','') !~ '^[A-Za-z0-9_-]{86}$'
     or coalesce(message->>'Pub','') !~ '^[A-Za-z0-9_-]{43}$'
     or pg_catalog.jsonb_typeof(message->'Answer') is distinct from 'boolean'
     or pg_catalog.jsonb_typeof(message->'Temp') is distinct from 'boolean'
     or pg_catalog.jsonb_typeof(message->'Time') is distinct from 'number'
     or pg_catalog.jsonb_typeof(message->'Name') is distinct from 'string'
     or pg_catalog.octet_length(message->>'Name') > 200
     or pg_catalog.jsonb_typeof(message->'SDP') is distinct from 'string'
     or pg_catalog.octet_length(message->>'SDP') > 32768
     or coalesce(message->>'SDP','') not like 'v=0%'
  then return false; end if;
  perform 1 from lantern_private.leases where route_id=destination and expires>now_at for update;
  if not found then return false; end if;
  delete from lantern_private.offers where dest=destination and sent_at<=now_at-interval '40 seconds';
  if (select count(*) from lantern_private.offers where dest=destination)>=16 then return false; end if;
  insert into lantern_private.offers(dest,session_id,is_answer,envelope)
    values(destination,message->>'Key',(message->>'Answer')::boolean,message)
    on conflict (dest,session_id,is_answer) do nothing;
  return true;
end;
$body$;
revoke all on function public.lantern_poll(text,text) from public, anon, authenticated;
revoke all on function public.lantern_post(text,jsonb) from public, anon, authenticated;
grant execute on function public.lantern_poll(text,text) to anon;
grant execute on function public.lantern_post(text,jsonb) to anon;
notify pgrst, 'reload schema';
commit;
