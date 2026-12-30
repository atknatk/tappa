SET lc_messages = 'C'; SET lock_timeout = '5s'; SET statement_timeout = '30s';
BEGIN;
DO $$ BEGIN
  IF current_database() <> 'tappa' OR current_setting('port') <> '5432' THEN RAISE EXCEPTION 'DUR: hedef yanlis'; END IF;
  IF EXISTS (SELECT 1 FROM pg_auth_members WHERE member = 'tappa_owner'::regrole) THEN RAISE EXCEPTION 'DUR: onceki uyelik var'; END IF;
END $$;
GRANT tappa_opdefiner TO tappa_owner WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;
GRANT tappa_resolver TO tappa_owner WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;
GRANT tappa_identitydefiner TO tappa_owner WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;
GRANT tappa_feedwriter TO tappa_owner WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;
GRANT tappa_holdingdefiner TO tappa_owner WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;
DO $$ BEGIN
  IF (SELECT count(*) FROM pg_auth_members WHERE member = 'tappa_owner'::regrole) <> 5
  OR (SELECT count(*) FROM pg_auth_members WHERE member = 'tappa_owner'::regrole AND admin_option AND NOT inherit_option AND NOT set_option) <> 5
  THEN RAISE EXCEPTION 'DUR: bes satir t,f,f degil'; END IF;
END $$;
COMMIT;
SELECT r.rolname, m.admin_option, m.inherit_option, m.set_option FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid WHERE m.member = 'tappa_owner'::regrole ORDER BY 1;
