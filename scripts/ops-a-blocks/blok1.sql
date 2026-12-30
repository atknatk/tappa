SET lc_messages = 'C'; SET default_transaction_read_only = on;
SELECT current_database(), inet_server_port(), current_setting('port'), current_setting('cluster_name'), current_setting('server_version_num'), pg_is_in_recovery();
SELECT current_user, rolsuper FROM pg_roles WHERE rolname = current_user;
SELECT rolname FROM pg_roles WHERE rolname IN ('tappa_owner','tappa_opdefiner','tappa_resolver','tappa_identitydefiner','tappa_feedwriter','tappa_holdingdefiner') ORDER BY 1;
SELECT r.rolname, m.admin_option, m.inherit_option, m.set_option, m.grantor::regrole FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid WHERE m.member = 'tappa_owner'::regrole ORDER BY 1;
SELECT n FROM unnest(ARRAY['tappa_opdefiner','tappa_resolver','tappa_identitydefiner','tappa_feedwriter','tappa_holdingdefiner']) n WHERE has_schema_privilege(n, 'public', 'CREATE');
SELECT count(*) FROM pg_namespace n, aclexplode(n.nspacl) a WHERE n.nspname = 'public' AND a.grantee = 0 AND a.privilege_type = 'CREATE';
