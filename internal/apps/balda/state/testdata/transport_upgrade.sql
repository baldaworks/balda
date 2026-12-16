-- Input shared by SQLite v78 and PostgreSQL v43, before managed connections.
INSERT INTO balda_session_metadata
    (session_id, user_id, chat_id, topic_id, channel_type, address_key, address_json,
     agent_name, workspace_dir, branch_name, archive_id, status, updated_at)
VALUES
    ('tg-70-0', 'fixture-user', 70, 0, 'telegram', '70:0', '{"chat_id":70,"topic_id":0}',
     'agent', '', '', 'archive-main', 'active', '2026-10-01T00:00:00Z'),
    ('tg-70-9', 'fixture-user', 70, 9, 'telegram', '70:9', '{"chat_id":70,"topic_id":9}',
     'agent', '', '', 'archive-topic', 'active', '2026-10-01T00:00:00Z');

INSERT INTO balda_scheduled_jobs
    (job_id, session_id, channel_type, address_key, address_json, content, schedule_spec,
     next_run_at, created_at, updated_at, source, target_kind, target_key)
VALUES
    ('follow-up', 'tg-70-9', 'telegram', '70:9', '{"chat_id":70,"topic_id":9}', 'Review', '@once',
     '2027-01-01T09:00:00Z', '2026-10-01T00:00:00Z', '2026-10-01T00:00:00Z',
     'internal', 'locator', 'telegram:70:9');

INSERT INTO balda_telegram_offsets (bot_key, "offset", updated_at)
VALUES ('balda-default', 123, '2026-10-01T00:00:00Z');

INSERT INTO balda_managed_aliases (name,locator_ref,version,created_at,updated_at)
VALUES ('team','telegram:70:9',1,'2026-10-01T00:00:00Z','2026-10-01T00:00:00Z');
INSERT INTO balda_users(user_id,display_name,username,normalized_username,status,role,credential_state,must_change,credential_version,version,created_at,updated_at)
VALUES ('fixture-user','Operator','operator','operator','active','operator','disabled',0,1,1,'2026-10-01T00:00:00Z','2026-10-01T00:00:00Z');
INSERT INTO balda_user_bindings(binding_id,user_id,channel_type,principal,created_at,updated_at)
VALUES ('fixture-binding','fixture-user','telegram','70','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z');
INSERT INTO balda_archive_sessions(archive_id,channel_type,address_key,status,observed_at,record_json)
VALUES ('archive-topic','telegram','70:9','active','2026-10-01T00:00:00Z','{"ID":"archive-topic","Location":{"Channel":"telegram","AddressKey":"70:9"}}');
INSERT INTO balda_archive_lifecycle_intents(token,channel_type,address_key,outcome,record_json)
VALUES ('fixture-intent','telegram','70:9','pending','{"Token":"fixture-intent","Session":{"ID":"archive-topic","Location":{"Channel":"telegram","AddressKey":"70:9"}}}');

INSERT INTO balda_user_bindings(binding_id,user_id,channel_type,principal,created_at,updated_at)
VALUES ('slack-binding','fixture-user','slackagent','T1:U1','2026-10-01T00:00:00Z','2026-10-01T00:00:00Z');
