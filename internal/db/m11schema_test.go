package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/store"
)

// m11schema_test.go -- migrations 00037 and 00038 (M11 API-1) against real Postgres, and the
// general catalogue test ADR 0028 §1 (and CLAUDE.md §6, "`arwd` varsayılanına güvenilmez") asks
// for: from M11 on, every NEW table, column and function is held to a written matrix, on a
// database migrated under PRODUCTION's default ACL.

// ---------------------------------------------------------------- the matrix --

// preM11Relations, preM11Columns, preM11Functions and preM11Sequences are the schema's objects
// at migration 00035 -- the day the `arwd` rule became permanent (ADR 0028 §1: "kalıcıdır").
// FROZEN: nothing is ever added here. Anything the catalogue holds beyond them is new, and a new
// object must be in the matrix below or this test is red.
var preM11Relations = []string{
	"admin_sessions", "admin_users", "audit_log", "billing_periods", "departments", "employee_invites",
	"employees", "goose_db_version", "legal_documents", "locations", "operator_audit_log",
	"operator_read_tickets", "password_resets", "platform_admins", "platform_sessions", "policies",
	"policy_attachments", "policy_versions", "sessions", "tags", "tenant_branding", "tenants",
	"transaction_reviews", "transactions",
}

var preM11Columns = map[string]string{
	"admin_sessions":        "id,tenant_id,admin_user_id,token_hash,created_at,last_used_at,revoked_at",
	"admin_users":           "id,tenant_id,full_name,email,password_hash,role,status,created_at,last_login_at",
	"audit_log":             "id,tenant_id,actor_id,action,target,detail,at",
	"billing_periods":       "id,tenant_id,period_month,period_from,period_to,timezone,plan,free_period,employee_count,unstamped_employees,unit_price,currency,amount_due,closed_by,closed_at,created_at",
	"departments":           "id,tenant_id,location_id,name,shift_start,shift_end,overnight,created_at",
	"employee_invites":      "id,tenant_id,employee_id,code_hash,created_at,expires_at,used_at,cancelled_at,consented_at,consent_binding_hash",
	"employees":             "id,tenant_id,location_id,department_id,full_name,role,email,status,invited_at,activated_at,deactivated_at,created_at",
	"goose_db_version":      "id,version_id,is_applied,tstamp",
	"legal_documents":       "id,slug,body,published_at,published_by",
	"locations":             "id,tenant_id,name,static_ips,gps_lat,gps_lng,shift_start,shift_end,overnight,created_at,wifi_ssid",
	"operator_audit_log":    "id,at,kind,session_id,actor_admin_id,target_admin_id,target_tenant_id,target_scope,page_number,page_size,detail",
	"operator_read_tickets": "id,ticket_hash,session_id,kind,target_tenant_id,audit_id,created_at,created_xact,expires_at,consumed_at",
	"password_resets":       "id,tenant_id,admin_user_id,token_hash,created_at,expires_at,used_at,cancelled_at",
	"platform_admins":       "id,email,display_name,status,password_hash,totp_secret_sealed,totp_last_step,totp_failures,totp_locked_until,last_login_at,enroll_token_hash,enroll_issued_at,enroll_expires_at,enroll_used_at,created_at",
	"platform_sessions":     "id,admin_id,token_hash,created_at,mfa_verified_at,last_used_at,revoked_at",
	"policies":              "id,tenant_id,name,layer,enabled,created_at,created_by",
	"policy_attachments":    "id,tenant_id,policy_id,resource,created_at",
	"policy_versions":       "id,tenant_id,policy_id,version_no,document,created_at,created_by",
	"sessions":              "id,tenant_id,employee_id,token_hash,device_info,created_at,last_used_at,revoked_at",
	"tags":                  "uid,tenant_id,location_id,aes_key_ref,last_ctr,status,retired_at,replaced_by,created_at,encoded_at,app_key_ref",
	"tenant_branding":       "tenant_id,accent,logo,logo_sha256,logo_mime,logo_width,logo_height,created_at,updated_at,updated_by",
	"tenants":               "id,name,vat_number,business_type,structure,plan,timezone,created_at,price_per_employee_month,vat_verified,vat_checked_at",
	"transaction_reviews":   "id,tenant_id,transaction_id,reviewer_id,outcome,note,reviewed_at",
	"transactions":          "id,tenant_id,employee_id,location_id,department_id,tag_uid,ctr,type,occurred_at,source_ip,ip_match,gps_lat,gps_lng,gps_match,sun_valid,trust,verdict,note,channel,entered_by,practice,queued,created_at,policy_version_id,matched_sid,policy_layer,policy_context",
}

var preM11Functions = []string{
	"op_begin_read(text,text,jsonb)", "op_close_session(text)",
	"op_complete_enrollment(uuid,text,text,bytea,bigint,text)", "op_open_session(uuid,text,bigint)",
	"op_publish_legal(text,text,text)", "op_read_audit(text,text,text,integer,integer)",
	"op_read_legal_versions(text,text,integer,integer)", "op_read_tenant_billing(text,text,uuid,integer)",
	"op_read_tenant_detail(text,text,uuid)", "op_read_tenant_plaques(text,text,uuid)",
	"op_read_tenant_vat(text,text,uuid)", "op_read_tenants(text,text,text,integer,integer)",
	"op_record_auth_event(text,text,uuid)", "op_record_vat_check(text,uuid,text,boolean)",
	"op_touch_session(text)", "resolve_admin_by_email(citext)", "resolve_admin_session_by_token_hash(text)",
	"resolve_invite_by_code_hash(text)", "resolve_password_reset_by_token_hash(text)",
	"resolve_session_by_token_hash(text)", "resolve_tag_by_uid(character)",
	"tappa_audit_at_is_the_wall_clock()", "tappa_billing_amount_due(boolean,numeric,integer)",
	"tappa_check_transaction_review()",
	"tappa_employee_is_billable(text,timestamp with time zone,timestamp with time zone,timestamp with time zone,timestamp with time zone)",
	"tappa_employee_lifecycle_status(timestamp with time zone,timestamp with time zone)",
	"tappa_first_chargeable_month(text,timestamp with time zone,text)", "tappa_forbid_app_key_ref_rewrite()",
	"tappa_forbid_counter_rewind()", "tappa_forbid_encoded_at_at_insert()", "tappa_forbid_encoded_at_rewrite()",
	"tappa_forbid_mutation()", "tappa_forbid_revocation_reset()", "tappa_forbid_unencoded_activation()",
	"tappa_local_month_start(date,text)",
}

var preM11Sequences = []string{"goose_db_version_id_seq"}

// m11Roles are the roles every matrix row is read for. A role absent from a row holds NOTHING
// on that object.
var m11Roles = []string{"tappa_app", "tappa_operator", "tappa_opdefiner", "tappa_resolver", "tappa_holdingdefiner", "tappa_feedwriter", "tappa_identitydefiner"}

// m11TableACL is one role's whole reach on one table: the columns per verb (attnum order, ""
// for none) and the table-level verbs.
type m11TableACL struct {
	Select, Insert, Update                string
	Delete, Truncate, References, Trigger bool
}

// m11Tables is every table born at or after migration 00037, role by role.
var m11Tables = map[string]map[string]m11TableACL{
	// 00069 (M14-03, ADR 0031 §5.1): the panel administrator's identity -- TENANT-SCOPE-LESS
	// (m11ScopelessTables). NOBODY holds anything at 00069: tappa_app never will (ADR 0031 §6:
	// "tappa_app, tappa_operator, tappa_opdefiner yetkisiz"); tappa_identitydefiner and
	// tappa_resolver get their column grants with the functions that need them (M14-04, M14-05),
	// which write their rows here.
	//
	// 00071 (M14-04, ADR 0031 §5.2): the first column grants, each with the function that reads or
	// writes it -- tappa_resolver what resolve_identity_by_email returns and filters on;
	// tappa_identitydefiner the person's lock, the landing hint, the login stamp and (2026-10-23, the
	// user's decision) the digest identity_open_session re-checks under the lock.
	// 00072 (M14-05, ADR 0031 §5.2): what the M14-05 bodies read and write of an identity -- the
	// address, the digest, the verification and the confirmation window; never an e-mail write
	// (K-15). identitycatalog_test.go holds the union inside the ADR's matrix and shows every column
	// used. 00074 (M14-08, named exception 2): the identity's birth at registration --
	// identity_create_for_signup INSERTs (email, password_hash) and nothing else (no mailbox proof).
	// 00082 (M14-06b, ADR 0031 §5.2, §5.8) uses the same INSERT, granted by 00074: identity_reconcile()
	// births the identity of an e-mail group that has none, with the chosen row's digest.
	"admin_identities": {
		"tappa_resolver": {Select: "id,email,password_hash,email_verified_at"},
		"tappa_identitydefiner": {
			Select: "id,email,password_hash,email_verified_at,confirm_opened_at,confirm_open_until,confirm_scope,last_used_tenant",
			Insert: "email,password_hash",
			// 00101 (T173 EC-1, ADR 0044 §5.2, the user's decision K-E1 of 2026-11-12): + email -- the address
			// change's identity_change_email and its undo, identity_revert_email_change (the first e-mail write).
			Update: "email,password_hash,email_verified_at,confirm_opened_at,confirm_open_until,confirm_scope,last_used_tenant,last_login_at",
		},
	},
	// 00072 (M14-05, ADR 0031 §5.1): the identity's reset links, verification links and event log --
	// TENANT-SCOPE-LESS (m11ScopelessTables). tappa_app holds nothing (ADR 0031 §6). The resolver
	// reads what its two token resolvers return and filter on; the definer issues, withdraws and
	// consumes resets (identity_open_reset / _withdraw_reset / identity_consume_reset), issues and
	// consumes verifications, writes events and sweeps them (the one DELETE, 90 days -- R17).
	"admin_identity_resets": {
		"tappa_resolver": {Select: "id,identity_id,token_hash,expires_at,used_at,cancelled_at"},
		"tappa_identitydefiner": {
			Select: "id,identity_id,token_hash,expires_at,used_at,cancelled_at",
			Insert: "identity_id,token_hash,expires_at",
			Update: "used_at,cancelled_at",
		},
	},
	"admin_identity_verifications": {
		"tappa_resolver": {Select: "id,identity_id,token_hash,expires_at,used_at"},
		// 00084 (M14-22): + purpose -- written by identity_request_verification, read by
		// identity_link_by_email; + created_at, the link's birth -- the candidates' bound.
		// 00101 (T173 EC-1): + address (the new address of a 'change' link, the old one of a 'revert' link)
		// and cancelled_at (a link retired unspent); 00103: DELETE -- identity_sweep_events' address links.
		"tappa_identitydefiner": {
			Select: "id,identity_id,token_hash,created_at,expires_at,used_at,purpose,address,cancelled_at",
			Insert: "identity_id,token_hash,expires_at,purpose,address",
			Update: "used_at,cancelled_at",
			Delete: true,
		},
	},
	"admin_identity_events": {
		"tappa_identitydefiner": {Select: "created_at", Insert: "identity_id,event,detail", Delete: true},
	},
	// 00077 (M14-15, ADR 0031 §5.1): the administrator invitation -- TENANT-SCOPED (the RLS five).
	// tappa_app (the owner's panel) reads every column but token_hash (a lookup by token is the
	// resolver's), issues an invitation by naming it (created_at, used_at and cancelled_at are not its
	// to write) and cancels it (cancelled_at alone) -- never deletes. tappa_resolver reads what
	// resolve_admin_invite_by_token_hash returns and filters on; tappa_identitydefiner reads the
	// invitation it accepts and spends it (used_at alone -- ADR 0031 §5.2's matrix).
	"admin_invites": {
		"tappa_app": {
			Select: "id,tenant_id,email,full_name,role,invited_by,created_at,expires_at,used_at,cancelled_at",
			Insert: "tenant_id,email,full_name,role,token_hash,invited_by,expires_at",
			Update: "cancelled_at",
		},
		"tappa_resolver": {Select: "id,tenant_id,role,token_hash,expires_at,used_at,cancelled_at"},
		"tappa_identitydefiner": {
			Select: "id,tenant_id,email,full_name,role,token_hash,expires_at,used_at,cancelled_at",
			// 00186 (Q13-S3, ADR 0051 §2.9.8): + email, full_name, cancelled_at -- identity_erase_tenant_invites'
			// placeholders and the pending rows' cancellation.
			Update: "email,full_name,used_at,cancelled_at",
		},
	},
	// 00078 (M14-17, ADR 0031 §5.1, §5.10): the registration drafts -- TENANT-SCOPE-LESS
	// (m11ScopelessTables). tappa_app holds nothing (ADR 0031 §6). The resolver reads the key and the
	// six columns it returns (the draft: the 2026-10-26 user decision); the definer opens a draft,
	// reads and consumes it, and sweeps it (the one DELETE -- R17).
	"admin_signup_claims": {
		"tappa_resolver": {Select: "id,token_hash,email,draft,password_hash,expires_at,used_at"},
		"tappa_identitydefiner": {
			Select: "id,token_hash,email,draft,password_hash,expires_at,used_at",
			Insert: "token_hash,email,draft,password_hash,expires_at",
			Update: "used_at",
			Delete: true,
		},
	},
	// 00037 (K-17's queue): the worker reads it, a request is queued by naming the employee
	// (the queue's order, the lease and the tries start at their defaults), the lease and the
	// try count move, and a sent request leaves (DELETE). No column for a code exists at all.
	"invite_requests": {
		"tappa_app": {
			Select: "tenant_id,employee_id,requested_at,lease_until,attempts",
			Insert: "tenant_id,employee_id",
			Update: "lease_until,attempts",
			Delete: true,
		},
	},
	// 00041/00042 (M11 API-1a, ADR 0027 §1, §3): the holding tables -- TENANT-SCOPE-LESS
	// (m11ScopelessTables). tappa_app holds nothing (ADR 0028 §1's row: "hiçbir fiil"); the op_*
	// of 00042 write and read them through tappa_opdefiner's column grants; tappa_holdingdefiner
	// holds ADR 0027 §3's holding_members row -- SELECT on the four membership columns, UPDATE on
	// lock_anchor alone -- and nothing on holdings.
	"holdings": {
		"tappa_opdefiner": {Select: "id,name,created_at", Insert: "name"},
		// 00062 (GRP-1): holding_group reads the holding's name (and its key, to join on).
		"tappa_holdingdefiner": {Select: "id,name"},
	},
	"holding_members": {
		"tappa_opdefiner": {
			Select: "holding_id,member_tenant_id,joined_at,left_at",
			Insert: "holding_id,member_tenant_id",
			Update: "left_at",
		},
		"tappa_holdingdefiner": {
			Select: "holding_id,member_tenant_id,joined_at,left_at",
			Update: "lock_anchor",
		},
	},
	// 00046 (M11 API-1c, ADR 0027 §9): the site's projection. tappa_app READS it, column by
	// column, sun_valid NOT among them (K-1h), and writes nothing; the one writer is holding_feed,
	// whose owner inserts the projection's columns and reads the two conflict targets (their
	// columns and their predicates' -- a targeted ON CONFLICT needs SELECT on both).
	"site_punches": {
		"tappa_app": {
			Select: "tenant_id,id,transaction_id,employer_tenant_id,employer_api_code,employee_id,employee_ref,employee_code," +
				"employee_name,site_location_id,site_tag_uid,ctr,bucket_hour,occurred_at,channel,type,outcome,ctr_gap,created_at",
		},
		"tappa_holdingdefiner": {
			Select: "tenant_id,employee_id,site_tag_uid,ctr,sun_valid,bucket_hour,outcome",
			Insert: "tenant_id,transaction_id,employer_tenant_id,employer_api_code,employee_id,employee_ref,employee_code," +
				"employee_name,site_location_id,site_tag_uid,ctr,sun_valid,bucket_hour,occurred_at,channel,type,outcome,ctr_gap",
		},
	},
	// 00048/00049 (M11 API-2, ADR 0028 §1, §4-§6): the punch feed. tappa_app READS the counter and
	// the events and writes neither (the triggers are the one writer); it creates and changes its
	// endpoint (never the tenant) and moves a delivery's lease and result (API-9, API-10). The two
	// writers -- tappa_feedwriter (punch_feed, feed_open_counter) and tappa_holdingdefiner
	// (holding_feed, K-31) -- make the counter exist, lock and raise it, insert the event and the
	// delivery, and read the endpoint's id, tenant and switch: never its url or its key (K-34).
	"feed_counters": {
		"tappa_app":            {Select: "tenant_id,last_seq"},
		"tappa_feedwriter":     {Select: "tenant_id,last_seq", Insert: "tenant_id,last_seq", Update: "last_seq"},
		"tappa_holdingdefiner": {Select: "tenant_id,last_seq", Insert: "tenant_id,last_seq", Update: "last_seq"},
	},
	// 00067 (M15-13, ADR 0032 §B.6): direction_source -- tappa_app reads it (the API), both writers
	// insert it (the event's snapshot), nobody updates it.
	// 00168 (M17-46; the user's approval of 2026-12-24, CLAUDE.md §4.3): the own-tenant writer inserts version and
	// status (a void's event is version 2, 'voided') and reads the columns its void arm keys on and copies; the
	// holding writer's list does not move (a holding record is never voided -- ADR 0027 §2 untouched).
	"punch_events": {
		"tappa_app": {Select: "tenant_id,seq,punch_id,punch_tenant_id,roles,version,status,punch_time,recorded_at,channel," +
			"direction,employee_id,employee_ref,employee_code,employee_company,location_id,location_ref,location_name,location_company,tag_uid,created_at," +
			"direction_source"},
		"tappa_feedwriter":     {Select: fvReadColumns, Insert: feedwriterEventInsertColumns},
		"tappa_holdingdefiner": {Insert: holdingEventInsertColumns},
	},
	"webhook_endpoints": {
		"tappa_app": {
			Select: "tenant_id,id,url,signing_key_sealed,active,created_at,rotated_at",
			Insert: "tenant_id,id,url,signing_key_sealed,active",
			Update: "url,signing_key_sealed,active,rotated_at",
		},
		"tappa_feedwriter":     {Select: "tenant_id,id,active"},
		"tappa_holdingdefiner": {Select: "tenant_id,id,active"},
	},
	// 00051 (M11 API-3, ADR 0028 §1, §3): the integration API's keys. tappa_app reads every column
	// but token_hash (only the resolver needs it), inserts a key by naming it, its hash, its hint
	// and its issuer, and updates revoked_at and last_used_at alone -- never deletes; the seventh
	// resolver's owner reads the resolution's four columns.
	"api_keys": {
		"tappa_app": {
			Select: "tenant_id,id,name,prefix_hint,created_by,created_at,last_used_at,revoked_at",
			Insert: "tenant_id,name,token_hash,prefix_hint,created_by",
			Update: "last_used_at,revoked_at",
		},
		"tappa_resolver": {Select: "tenant_id,id,token_hash,revoked_at"},
	},
	// 00108 (M16-03, ADR 0045 §2.3): the native app's devices. tappa_app reads every column but
	// public_key and key_digest (only the resolver needs the key), inserts a device by naming its
	// tenant, person, platform, key and label, and updates last_used_at and revoked_at alone -- never
	// deletes; the device resolver's owner reads the resolution's five columns.
	"app_devices": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,platform,device_label,created_at,last_used_at,revoked_at",
			Insert: "tenant_id,employee_id,platform,public_key,device_label",
			Update: "last_used_at,revoked_at",
		},
		"tappa_resolver": {Select: "id,tenant_id,employee_id,public_key,revoked_at"},
	},
	// 00108 (M16-03): the single-use request nonces. tappa_app reads every column (the consumption's
	// WHERE names nonce_hash; no query returns it), inserts a nonce by naming its tenant, device,
	// hash and expiry (created_at is the database's now()), stamps consumed_at alone, and deletes the
	// dead ones (the sweep -- fail-closed). tappa_resolver reaches nothing here.
	"app_request_nonces": {
		"tappa_app": {
			Select: "id,tenant_id,device_id,nonce_hash,created_at,expires_at,consumed_at",
			Insert: "tenant_id,device_id,nonce_hash,expires_at",
			Update: "consumed_at",
			Delete: true,
		},
	},
	// 00111 (M16-19, ADR 0045 §2.5): the live QR screens. tappa_app reads every column but
	// session_hash (only the session resolver matches it; pairing_code_hash is readable because the
	// pairing's WHERE names it), inserts a screen by naming its tenant, location, code digest and
	// expiry (id and created_at are the database's), and updates the four state columns alone -- the
	// one-way trigger holds their history; never deletes. The three resolvers' owner reads the
	// resolutions' seven columns (and id, tenant_id, active of locations -- m11Columns).
	"live_qr_displays": {
		"tappa_app": {
			// last_seen_at since 00114 (M16-20): the poll's stamp, read and updated, never inserted.
			Select: "id,tenant_id,location_id,pairing_code_hash,pairing_expires_at,paired_at,created_at,revoked_at,last_seen_at",
			Insert: "tenant_id,location_id,pairing_code_hash,pairing_expires_at",
			Update: "pairing_code_hash,paired_at,session_hash,revoked_at,last_seen_at",
		},
		"tappa_resolver": {Select: "id,tenant_id,location_id,pairing_code_hash,pairing_expires_at,session_hash,revoked_at"},
	},
	// 00115 (M16-23, ADR 0026 Bedel 3, ADR 0045 §2.5): the manager-approved activation's requests.
	// tappa_app reads every column (binding_hash because the phone's read and the collection's WHERE
	// name it -- no query returns it), inserts a request by naming its tenant, employee, invitation,
	// client, binding, code and expiry (id and created_at are the database's), and updates the five
	// state columns alone -- the one-way trigger holds their history; never deletes. No resolver reads
	// it (every request is reached from a tenant already known).
	"activation_requests": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,invite_id,client,binding_hash,pairing_code,created_at,expires_at,decision,decided_at,decided_by,withdrawn_at,collected_at",
			Insert: "tenant_id,employee_id,invite_id,client,binding_hash,pairing_code,expires_at",
			Update: "decision,decided_at,decided_by,withdrawn_at,collected_at",
		},
	},
	// 00122 (M17-03, ADR 0052 Ç1): a manager's location scope. tappa_app reads every column (scope_gen
	// because the one reader compares it with the manager's), inserts a row by naming its tenant, manager,
	// location and writer (id, scope_gen and created_at are the database's -- the generation trigger
	// stamps scope_gen, clock_timestamp() created_at), deletes rows (a scope is set again by replacing
	// its rows; each delete statement carries the owners' predicate), and never updates. No other role --
	// the identity definer and the resolvers included -- reaches it.
	"admin_user_scopes": {
		"tappa_app": {
			Select: "id,tenant_id,admin_user_id,location_id,scope_gen,created_by,created_at",
			Insert: "tenant_id,admin_user_id,location_id,created_by",
			Delete: true,
		},
	},
	// 00123 (M17-05, ADR 0052 K6, Ç6): the employee card's tables. The two dictionaries: tappa_app reads
	// every column, inserts and updates by column (id and created_at are the database's) and deletes -- a
	// row a card names is refused by 00124's employees keys (ON DELETE RESTRICT). The employment-type
	// labels: the values are fixed, only the label is inserted and edited, never deleted.
	"positions": {
		"tappa_app": {
			Select: "id,tenant_id,name,is_active,created_at",
			Insert: "tenant_id,name,is_active",
			Update: "name,is_active",
			Delete: true,
		},
	},
	"company_labels": {
		"tappa_app": {
			Select: "id,tenant_id,code,name,is_active,created_at",
			Insert: "tenant_id,code,name,is_active",
			Update: "code,name,is_active",
			Delete: true,
		},
	},
	"employment_type_labels": {
		"tappa_app": {
			Select: "tenant_id,employment_type,label",
			Insert: "tenant_id,employment_type,label",
			Update: "label",
		},
	},
	// The personal details (K6): SELECT, INSERT and a column-listed UPDATE, no DELETE (erasure is
	// M16-61's / Q13's); no other role -- the feed writer and the holding definer included -- and the two
	// BYPASSRLS ops roles are taken back in the same migration where they exist.
	"employee_personal_details": {
		"tappa_app": {
			Select: "employee_id,tenant_id,nickname,gender,birth_date,nationality,id_card_number,passport_number,address,phone_primary,phone_secondary,greeting_language,greetings_enabled",
			Insert: "employee_id,tenant_id,nickname,gender,birth_date,nationality,id_card_number,passport_number,address,phone_primary,phone_secondary,greeting_language,greetings_enabled",
			Update: "nickname,gender,birth_date,nationality,id_card_number,passport_number,address,phone_primary,phone_secondary,greeting_language,greetings_enabled",
		},
	},
	// The dated pay type (Ç6: never an amount): a period's start and employee never move, its type changes
	// in place and its end closes; no DELETE. The EXCLUDE constraint (btree_gist) holds the non-overlap.
	"employee_pay_periods": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,pay_type,start_date,end_date,created_at",
			Insert: "tenant_id,employee_id,pay_type,start_date,end_date",
			Update: "pay_type,end_date",
		},
	},
	// 00127 (M17-08, ADR 0052): the dated home-unit history -- append-only for every role
	// (tappa_forbid_mutation, row and TRUNCATE). tappa_app reads every column and inserts a row by naming
	// the employee, the unit, the Monday and the writer; id, source (DEFAULT 'panel': every row it writes
	// is a panel row) and created_at (clock_timestamp(), a resolver tie-break) are the database's; no
	// UPDATE, no DELETE. No other role reaches it.
	"employee_unit_assignments": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,location_id,department_id,effective_from,source,created_by,created_at",
			Insert: "tenant_id,employee_id,location_id,department_id,effective_from,created_by",
		},
	},
	// 00142 (M17-12, ADR 0052): the shift plan. The plan rows and the log are append-only for every role
	// (tappa_forbid_mutation, row and TRUNCATE): tappa_app reads every column and inserts every column but id and
	// created_at (the database's); no UPDATE, no DELETE. A template is deleted once -- UPDATE (deleted_by) alone;
	// deleted_at is the trigger's. A slot is configuration: SELECT and INSERT. No other role reaches them.
	// 00178 (M17-44b): source on the plan and the log -- SELECT alone; every row writes its DEFAULT, which reads the
	// /v1 runner's marker.
	"planned_shifts": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,location_id,department_id,work_date,start_time,end_time,created_by,created_at,source",
			Insert: "tenant_id,employee_id,location_id,department_id,work_date,start_time,end_time,created_by",
		},
	},
	"shift_log": {
		"tappa_app": {
			Select: "id,tenant_id,parent_id,kind,location_id,department_id,shift_id,template_id,source_monday,created_by,created_at,source",
			Insert: "tenant_id,parent_id,kind,location_id,department_id,shift_id,template_id,source_monday,created_by",
		},
	},
	"shift_templates": {
		"tappa_app": {
			Select: "id,tenant_id,location_id,department_id,name,source_monday,created_by,created_at,deleted_by,deleted_at",
			Insert: "tenant_id,location_id,department_id,name,source_monday,created_by",
			Update: "deleted_by",
		},
	},
	"shift_template_slots": {
		"tappa_app": {
			Select: "id,tenant_id,template_id,employee_id,day_offset,start_time,end_time,off_code",
			Insert: "tenant_id,template_id,employee_id,day_offset,start_time,end_time,off_code",
		},
	},
	// 00144 (M17-20, ADR 0052 Ç4/Ç7): leave in one model. The record and its steps are append-only for every role
	// (tappa_forbid_mutation, row and TRUNCATE): tappa_app reads every column and inserts every column but id and
	// created_at; no UPDATE, no DELETE. The types and the settings are configuration: SELECT, INSERT (M17-22's
	// materialiser) and UPDATE of their values. An entitlement is deleted once (UPDATE (deleted_by) alone); a holiday
	// keeps its date (UPDATE of name, kind, paid and deleted_by). deleted_at is a trigger's. No other role reaches them.
	"leave_records": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,type_code,start_date,end_date,born_status,origin,location_id,department_id,plan_entry_id,created_by,created_at,requester_link",
			Insert: "tenant_id,employee_id,type_code,start_date,end_date,born_status,origin,location_id,department_id,plan_entry_id,created_by,requester_link",
		},
	},
	"leave_steps": {
		"tappa_app": {
			Select: "id,tenant_id,record_id,step,reason,plan_entry_id,created_by,created_at",
			Insert: "tenant_id,record_id,step,reason,plan_entry_id,created_by",
		},
	},
	"leave_types": {
		"tappa_app": {
			Select: "tenant_id,code,requires_approval,active,full_pay_days,half_pay_days",
			Insert: "tenant_id,code,requires_approval,active,full_pay_days,half_pay_days",
			Update: "requires_approval,active,full_pay_days,half_pay_days",
		},
	},
	"hr_settings": {
		"tappa_app": {
			Select: "tenant_id,leave_divisor,weekly_off_cap,annual_default_days,badge_amber_days,holiday_credit",
			Insert: "tenant_id,leave_divisor,weekly_off_cap,annual_default_days,badge_amber_days,holiday_credit",
			Update: "leave_divisor,weekly_off_cap,annual_default_days,badge_amber_days,holiday_credit",
		},
	},
	"annual_leave_entitlements": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,days,effective_from,created_by,created_at,deleted_by,deleted_at",
			Insert: "tenant_id,employee_id,days,effective_from,created_by",
			Update: "deleted_by",
		},
	},
	"public_holidays": {
		"tappa_app": {
			Select: "id,tenant_id,holiday_date,name,kind,paid,created_by,created_at,deleted_by,deleted_at",
			Insert: "tenant_id,holiday_date,name,kind,paid,created_by",
			Update: "name,kind,paid,deleted_by",
		},
	},
	// 00161 (M17-31, ADR 0053 §2.1-§2.2): the week lock's event and its numbers-only snapshot -- append-only for every
	// role (tappa_forbid_mutation, row and TRUNCATE). tappa_app reads every column and inserts an event by naming its
	// unit, week, action and actor, a snapshot row by naming its lock, person and numbers; id, created_at
	// (clock_timestamp(), the state's order) and tx_id (pg_current_xact_id(), the snapshot seal's anchor) are the
	// database's; no UPDATE, no DELETE. No other role reaches them. 00176 (M17-47): source joins the SELECT and never the
	// INSERT -- its DEFAULT reads the /v1 runner's marker.
	"work_week_locks": {
		"tappa_app": {
			Select: "id,tenant_id,location_id,department_id,week_start,action,actor_id,created_at,tx_id,source",
			Insert: "tenant_id,location_id,department_id,week_start,action,actor_id",
		},
	},
	"work_week_lock_days": {
		"tappa_app": {
			Select: "id,tenant_id,lock_id,employee_id,work_date,unit_minutes,elsewhere_minutes,created_at",
			Insert: "tenant_id,lock_id,employee_id,work_date,unit_minutes,elsewhere_minutes",
		},
	},
	"work_week_lock_people": {
		// 00163 (M17-38) and 00164 (M17-39): the Phase E columns, SELECT and INSERT only (append-only, 00161).
		"tappa_app": {
			Select: "id,tenant_id,lock_id,employee_id,total_minutes,rows_seen,home,created_at,figures_version,worked_minutes,unbucketed,credit_days,owed_minutes,overtime_applies,planned_minutes",
			Insert: "tenant_id,lock_id,employee_id,total_minutes,rows_seen,home,figures_version,worked_minutes,unbucketed,credit_days,owed_minutes,overtime_applies,planned_minutes",
		},
	},
	// 00147 (M17-29, ADR 0052): the void of a record -- append-only for every role (tappa_forbid_mutation, row and
	// TRUNCATE): tappa_app reads every column and inserts every column but id and created_at; no UPDATE, no DELETE. No
	// other role reaches it.
	"transaction_voids": {
		"tappa_app": {
			Select: "id,tenant_id,transaction_id,reason,voided_by,created_at",
			Insert: "tenant_id,transaction_id,reason,voided_by",
		},
	},
	// 00160 (M17-28, ADR 0052 K2): the dated business day -- a person's cutoff history, their one-day exceptions and
	// the cascade's tier history, append-only for every role (tappa_forbid_mutation, row and TRUNCATE). tappa_app
	// reads every column and inserts a row by naming its subject, its day, its value and its writer; id, source
	// (DEFAULT 'panel': every row it writes is a panel row; the exceptions have no source) and created_at
	// (clock_timestamp(), a resolver tie-break) are the database's; no UPDATE, no DELETE. No other role reaches them.
	"employee_day_cutoff_history": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,effective_from,day_cutoff,source,created_by,created_at",
			Insert: "tenant_id,employee_id,effective_from,day_cutoff,created_by",
		},
	},
	"employee_day_cutoff_exceptions": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,day,day_cutoff,created_by,created_at",
			Insert: "tenant_id,employee_id,day,day_cutoff,created_by",
		},
	},
	"day_cutoff_tier_history": {
		"tappa_app": {
			Select: "id,tenant_id,level,location_id,department_id,effective_from,day_cutoff,source,created_by,created_at",
			Insert: "tenant_id,level,location_id,department_id,effective_from,day_cutoff,created_by",
		},
	},
	// 00128 (M17-10, ADR 0052): a panel member's own preferences -- configuration, not evidence. tappa_app
	// reads every column, inserts a row by naming its tenant, member, key and value (updated_at is the
	// database's: the DEFAULT and the BEFORE trigger), and updates the value alone (the upsert's one SET); no
	// DELETE. No other role reaches it.
	"admin_preferences": {
		"tappa_app": {
			Select: "tenant_id,admin_user_id,key,value,updated_at",
			Insert: "tenant_id,admin_user_id,key,value",
			Update: "value",
		},
	},
	// 00182 (M16-51, ADR 0051 §2.2): an employee's app password. tappa_app reads every column but the
	// digest (only the sign-in resolver compares it), inserts a row by naming its tenant, employee, digest
	// and address (set_at is the database's), updates the three together and deletes a row (M16-52's
	// deletion request). tappa_resolver reads the four columns the sign-in candidates join on and return.
	"employee_passwords": {
		"tappa_app": {
			Select: "tenant_id,employee_id,set_email,set_at",
			Insert: "tenant_id,employee_id,digest,set_email",
			Update: "digest,set_email,set_at",
			Delete: true,
		},
		"tappa_resolver": {Select: "tenant_id,employee_id,digest,set_email"},
	},
	// 00182 (M16-51, ADR 0051 §2.3): the e-mailed links. tappa_app reads every column (token_hash because
	// the page's WHERE names it -- no query returns it), inserts a link by naming its tenant, employee,
	// digest, address and expiry (id and created_at are the database's), stamps used_at and revoked_at
	// alone and deletes a link (M16-52). No resolver reads it: the page reaches it from the tenant its
	// token names.
	"employee_password_links": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,token_hash,link_email,created_at,expires_at,used_at,revoked_at",
			Insert: "tenant_id,employee_id,token_hash,link_email,expires_at",
			Update: "used_at,revoked_at",
			Delete: true,
		},
	},
	// 00052 (M11 API-4, ADR 0028 §1, §8): the Idempotency-Key ledger. tappa_app reads it, claims a
	// key by naming the tenant, the API key, the idempotency key and the request hash, writes the
	// result into status and result_ref alone, and deletes the expired rows (the lazy delete).
	// 00106 (issue #37, ADR 0047 §14.5): and the grant's namespace -- tappa_app reads and names
	// grant_id in a claim (exactly one of key_id and grant_id per row); UPDATE is unchanged.
	"api_idempotency": {
		"tappa_app": {
			Select: "tenant_id,key_id,idem_key,request_hash,status,result_ref,created_at,grant_id",
			Insert: "tenant_id,key_id,idem_key,request_hash,grant_id",
			Update: "status,result_ref",
			Delete: true,
		},
	},
	// T130 (00058): settled_at is READ (the sweep's WHERE, the log's window) and never written --
	// its trigger is its writer; DELETE is the sweep's, confined by the restrictive policy
	// webhook_deliveries_delete_settled to a settled row of the context's tenant older than 90 days.
	"webhook_deliveries": {
		"tappa_app": {
			Select: "tenant_id,id,endpoint_id,punch_event_seq,attempt,next_attempt_at,lease_until,state,last_status,last_error_class,created_at,delivered_at,settled_at",
			Update: "attempt,next_attempt_at,lease_until,state,last_status,last_error_class,delivered_at",
			Delete: true,
		},
		"tappa_feedwriter":     {Insert: "tenant_id,endpoint_id,punch_event_seq"},
		"tappa_holdingdefiner": {Insert: "tenant_id,endpoint_id,punch_event_seq"},
	},
	// 00068 (M15-15, ADR 0032 §C.2): the employee's claim of a missing half and the manager's
	// decision on it -- append-only, so tappa_app reads every column and inserts the ones a writer
	// names (id and created_at take their defaults: the database's clock), and updates and deletes
	// nothing. No other role reaches either: no definer, resolver or operator reads a claim.
	"punch_claims": {
		"tappa_app": {
			Select: "id,tenant_id,employee_id,anchor_transaction_id,kind,claimed_at,prefilled_at,created_at",
			Insert: "tenant_id,employee_id,anchor_transaction_id,kind,claimed_at,prefilled_at",
		},
	},
	"punch_claim_decisions": {
		"tappa_app": {
			Select: "id,tenant_id,claim_id,outcome,decided_by,approved_at,transaction_id,note,created_at",
			Insert: "tenant_id,claim_id,outcome,decided_by,approved_at,transaction_id,note",
		},
	},
	// 00097 / 00098 (T27, ADR 0043): the plan history -- append-only, written only by the tenants
	// trigger as whoever changes the plan (the owner today). tappa_app reads the three columns the
	// reader names (the panel's preview and close) and writes nothing; tappa_opdefiner the same three
	// (op_read_tenant_billing). Neither reads changed_by (which operator), id or recorded_at.
	"tenant_plan_history": {
		"tappa_app":       {Select: "tenant_id,plan,effective_from"},
		"tappa_opdefiner": {Select: "tenant_id,plan,effective_from"},
	},
	// 00104/00105/00107 (issue #37, ADR 0047 §14.1): the OAuth app registry -- TENANT-SCOPE-LESS
	// (m11ScopelessTables). tappa_app holds NOTHING (it learns an app through resolve_oauth_client);
	// the resolver reads the six columns resolve_oauth_client returns or compares (secret_hash, never
	// returned); the operator's definer reads every column but secret_hash, registers an app and
	// edits the secret, the redirect list and disabled_at -- never name or created_*; since 00167 (M17-43 S4) it
	// replaces allowed_scopes too (op_set_oauth_client_scopes).
	// 00185 (M16-55, ADR 0051 §2.9.4): an owner's request to delete the business. tappa_app reads every
	// column, inserts a request by naming its tenant, owner and confirmation address (id and requested_at
	// may be named -- §2.9.4's list -- but requested_at is the trigger's now()), and writes the completion,
	// the address's clearing and the send count alone; tappa_opdefiner reads it and writes the two operator
	// stamps. Nobody deletes.
	"business_deletion_requests": {
		"tappa_app": {
			Select: "id,tenant_id,requested_by,requested_at,approved_at,completed_at,cancelled_at,confirm_to,confirm_attempts",
			Insert: "id,tenant_id,requested_by,requested_at,confirm_to",
			Update: "completed_at,confirm_to,confirm_attempts",
		},
		"tappa_opdefiner": {
			Select: "id,tenant_id,requested_by,requested_at,approved_at,completed_at,cancelled_at,confirm_to,confirm_attempts",
			Update: "approved_at,cancelled_at",
		},
		// 00186 (Q13-S3, ADR 0051 §2.9.8): the identity erasure's predicate 2 -- an approved, open request, read
		// without a lock (never the owner, the time or the address).
		"tappa_identitydefiner": {Select: "id,tenant_id,approved_at,completed_at,cancelled_at"},
	},
	"oauth_clients": {
		"tappa_resolver": {Select: "id,name,redirect_uris,allowed_scopes,secret_hash,disabled_at"},
		"tappa_opdefiner": {
			Select: "id,name,redirect_uris,allowed_scopes,secret_hint,secret_rotated_at,created_at,created_by,disabled_at",
			Insert: "name,redirect_uris,allowed_scopes,secret_hash,secret_hint,created_by",
			Update: "redirect_uris,allowed_scopes,secret_hash,secret_hint,secret_rotated_at,disabled_at",
		},
	},
	// 00104/00105 (issue #37, ADR 0047 §14.2-§14.3): the three tenant tables. tappa_app reads every
	// column but the hashes (the resolvers are their one reader), inserts by naming what a writer
	// chooses -- never created_at (the one clock is the DEFAULT now()); oauth_tokens.expires_at is in
	// the list because a DEFAULT cannot read kind, and the equality CHECK binds it -- and updates the
	// one-way stamps alone. DELETE on codes and tokens only, confined by their restrictive policies;
	// grants are never deleted. The resolver reads what its two hash resolvers filter on and return,
	// and the grant's (id, tenant_id, client_id, revoked_at) for the token's join.
	"oauth_grants": {
		"tappa_app": {
			Select: "tenant_id,id,client_id,scopes,created_by,created_at,last_used_at,revoked_at,revoked_reason,revoked_by",
			Insert: "tenant_id,client_id,scopes,created_by",
			Update: "last_used_at,revoked_at,revoked_reason,revoked_by",
		},
		"tappa_resolver": {Select: "tenant_id,id,client_id,revoked_at"},
	},
	"oauth_codes": {
		"tappa_app": {
			Select: "tenant_id,id,client_id,created_by,redirect_uri,scopes,code_challenge,created_at,expires_at,consumed_at,grant_id",
			Insert: "tenant_id,code_hash,client_id,created_by,redirect_uri,scopes,code_challenge",
			Update: "consumed_at,grant_id",
			Delete: true,
		},
		"tappa_resolver": {Select: "tenant_id,id,code_hash,client_id,expires_at,consumed_at,grant_id"},
	},
	"oauth_tokens": {
		"tappa_app": {
			Select: "tenant_id,id,grant_id,kind,scopes,created_at,expires_at,used_at,revoked_at",
			Insert: "tenant_id,grant_id,kind,token_hash,scopes,expires_at",
			Update: "used_at,revoked_at",
			Delete: true,
		},
		"tappa_resolver": {Select: "tenant_id,id,grant_id,kind,token_hash,scopes,expires_at,used_at,revoked_at"},
	},
}

// holdingEventInsertColumns are the columns the holding writer inserts into punch_events (attnum order; version,
// status and created_at take their defaults). direction_source is 00067's (M15-13). Until M17-46 both feed writers
// inserted exactly these; the holding writer still does (the coordinator's decision EK 4).
const holdingEventInsertColumns = "tenant_id,seq,punch_id,punch_tenant_id,roles,punch_time,recorded_at,channel,direction,employee_id," +
	"employee_ref,employee_code,employee_company,location_id,location_ref,location_name,location_company,tag_uid,direction_source"

// feedwriterEventInsertColumns are the columns the own-tenant writer (punch_feed) inserts: the holding writer's and,
// since 00168 (M17-46), version and status -- a void's event names them (version 2, 'voided'); a punch's still
// takes the defaults (1, 'valid').
const feedwriterEventInsertColumns = "tenant_id,seq,punch_id,punch_tenant_id,roles,version,status,punch_time,recorded_at,channel,direction," +
	"employee_id,employee_ref,employee_code,employee_company,location_id,location_ref,location_name,location_company,tag_uid,direction_source"

// m11ScopelessTables are the matrix's tenant-scope-less tables (CLAUDE.md §6): ENABLE and FORCE
// row level security like every other, and NO policy at all -- no role that obeys RLS reads or
// writes them (a policy would be a door for somebody); the BYPASSRLS definers reach them through
// their column grants alone. Each carries its redline R5 waiver
// (TestHoldingSchema_AppRoleHasNoVerbOnHoldingTables reads the waivers).
var m11ScopelessTables = map[string]bool{"holdings": true, "holding_members": true, "admin_identities": true,
	// 00072 (M14-05).
	"admin_identity_resets": true, "admin_identity_verifications": true, "admin_identity_events": true,
	// 00078 (M14-17).
	"admin_signup_claims": true,
	// 00104 (issue #37, ADR 0047 §14.1).
	"oauth_clients": true}

// m11Column is one column added at or after 00037 to a table that existed before, with each
// role's verbs on it ("S", "I", "U" in that order; "" for nothing).
type m11Column struct {
	table, column string
	verbs         map[string]string
}

var m11Columns = []m11Column{
	// 00037. employees and locations hand tappa_app table-level SELECT/INSERT/UPDATE (00003,
	// 00002), which a new column falls under -- and the product writes these columns (the
	// panel's external ref; API-5/6). updated_at is writable but OWNED by its trigger:
	// TestEmployeeUpdatedAt_OnlyDirectoryColumnsOnEveryUpdatePath shows a written value is
	// overruled.
	// 00046 (M11 API-1c): and tappa_holdingdefiner reads the ref and the code -- the snapshot of
	// who tapped that holding_feed writes into the site's projection (K-1f).
	// 00049 (M11 API-2): and tappa_feedwriter reads both -- the punch event's snapshot (K-32).
	// 00055 (M11 API-8): and tappa_holdingdefiner reads the two names and updated_at -- a peer's
	// directory row (holding_directory; ADR 0027 §3's employees row, complete).
	{"employees", "external_ref", map[string]string{"tappa_app": "SIU", "tappa_holdingdefiner": "S", "tappa_feedwriter": "S"}},
	{"employees", "employee_code", map[string]string{"tappa_app": "SIU", "tappa_holdingdefiner": "S", "tappa_feedwriter": "S"}},
	{"employees", "first_name", map[string]string{"tappa_app": "SIU", "tappa_holdingdefiner": "S"}},
	{"employees", "last_name", map[string]string{"tappa_app": "SIU", "tappa_holdingdefiner": "S"}},
	{"employees", "updated_at", map[string]string{"tappa_app": "SIU", "tappa_holdingdefiner": "S"}},
	// 00043 (M11 API-1b): tappa_holdingdefiner reads a peer's venue ref (holding_tap_site).
	// 00049 (M11 API-2): and tappa_feedwriter (the event's venue snapshot).
	{"locations", "external_ref", map[string]string{"tappa_app": "SIU", "tappa_holdingdefiner": "S", "tappa_feedwriter": "S"}},
	// 00111 (M16-19): tappa_resolver reads active (and id, tenant_id) for the live QR tap's resolver.
	{"locations", "active", map[string]string{"tappa_app": "SIU", "tappa_resolver": "S"}},
	// 00038/00039 (K-22): tappa_app READS the gate and cannot write it; the one writer is the
	// operator's definer.
	// 00049 (M11 API-2): both feed writers read the gate (a delivery row only while it is open --
	// K-22, ADR 0028 §2).
	// 00051 (M11 API-3): and tappa_resolver -- the seventh resolver's join, with tenants.id the one
	// other column of tenants it reads (TestApiKeysCatalog pins the pair against every column).
	{"tenants", "api_enabled_at", map[string]string{"tappa_app": "S", "tappa_opdefiner": "SU", "tappa_holdingdefiner": "S", "tappa_feedwriter": "S", "tappa_resolver": "S"}},
	// 00042 (M11 API-1a): tappa_opdefiner READS the code too -- the code rule in both directions
	// (op_add_holding_member, op_enable_tenant_api) and op_read_holdings.
	// 00043 (M11 API-1b): and tappa_holdingdefiner reads the site's code (holding_tap_site).
	// 00049 (M11 API-2): and tappa_feedwriter (the event's company code).
	// 00105 (issue #37, ADR 0047 §14.3, §11.4): and tappa_resolver -- the OAuth token resolver carries it
	// beside api_enabled_at ("closed by the operator" is api_enabled_at NULL with a code).
	{"tenants", "api_code", map[string]string{"tappa_app": "S", "tappa_opdefiner": "SU", "tappa_holdingdefiner": "S", "tappa_feedwriter": "S", "tappa_resolver": "S"}},
	// 00063 (M10 OP-15, ADR 0025 §1): the suspension. tappa_app READS both through its table-level
	// SELECT (00001) and writes neither -- a customer that could would lift its own suspension
	// (00063's precondition refuses a table-level UPDATE or INSERT reaching it); the one writer is
	// the operator's definer, op_suspend_tenant / op_reinstate_tenant.
	// 00071 (M14-04): identity_memberships marks a suspended business in the switcher (K-10).
	// 00182 (M16-51, ADR 0051 §2.3.3, §2.4.2): and tappa_resolver -- the two staff resolvers' filter (a
	// suspended business sends no password link and takes no sign-in).
	{"tenants", "suspended_at", map[string]string{"tappa_app": "S", "tappa_opdefiner": "SU", "tappa_identitydefiner": "S", "tappa_resolver": "S"}},
	{"tenants", "suspension_reason", map[string]string{"tappa_app": "S", "tappa_opdefiner": "SU"}},
	// 00043 (M11 API-1b, ADR 0027 §4): the site of a tap on a peer's plaque. transactions hands
	// tappa_app table-level SELECT and INSERT (00005) and nothing else, which the new columns
	// fall under -- the tap path writes them (checkin), never updates them (§4.3).
	// The gate reads NEW, which needs no privilege; 00046 (API-1c) gives tappa_holdingdefiner
	// SELECT on them -- holding_feed's approval path reads the decided row by its key.
	// 00049 (M11 API-2): tappa_feedwriter reads site_tenant_id on an approval -- a site row's
	// approval is the holding trigger's, and punch_feed returns on it.
	// 00088 (T163, ADR 0038): the table-level INSERT these lines and 00064's / 00065's below lean on
	// is a column list since -- every column but id and created_at -- and all of them are on it, so
	// "SI" holds column by column (createdatgrant_test.go pins the list).
	{"transactions", "site_tenant_id", map[string]string{"tappa_app": "SI", "tappa_holdingdefiner": "S", "tappa_feedwriter": "S"}},
	{"transactions", "site_location_id", map[string]string{"tappa_app": "SI", "tappa_holdingdefiner": "S"}},
	{"transactions", "site_tag_uid", map[string]string{"tappa_app": "SI", "tappa_holdingdefiner": "S"}},
	// 00064 (M15-02, ADR 0032 §A.2): the business-day cutoff at its four levels. employees,
	// locations and departments hand tappa_app SELECT/INSERT/UPDATE table-wide (00003, 00002), which
	// the new column falls under -- the panel sets the override (M15-07). tenants hands it SELECT
	// table-wide and UPDATE column by column (00024): 00064 names day_cutoff there and nothing else,
	// and no INSERT -- a new tenant takes the 05:00 default. No other role reads a cutoff: the tap
	// path resolves it in GetEmployeeForTap, as tappa_app.
	{"employees", "day_cutoff", map[string]string{"tappa_app": "SIU"}},
	{"locations", "day_cutoff", map[string]string{"tappa_app": "SIU"}},
	{"departments", "day_cutoff", map[string]string{"tappa_app": "SIU"}},
	{"tenants", "day_cutoff", map[string]string{"tappa_app": "SU"}},
	// 00116 (M16-45, ADR 0050 (iv)): the owner's "real shifts" switch -- the same column-by-column
	// UPDATE as day_cutoff, and no other role: only the staff app's /me reads it, as tappa_app.
	{"tenants", "staff_shift_visible", map[string]string{"tappa_app": "SU"}},
	// 00117 (M16-30): the owner's My hours window -- the same column-by-column UPDATE.
	{"tenants", "staff_hours_weeks", map[string]string{"tappa_app": "SU"}},
	// 00166 (M17-42, ADR 0054): the connected business's two marks -- 00063's suspension pattern. tappa_app
	// READS both through its table-level SELECT (00001) and writes neither (00024's UPDATE is a column list
	// that does not name them; 00166's precondition refuses a table-level UPDATE or INSERT reaching them);
	// the one writer is the operator's definer, op_set_rms_connected / op_set_feed_corrections.
	{"tenants", "rms_connected_at", map[string]string{"tappa_app": "S", "tappa_opdefiner": "SU"}},
	// 00168 (M17-46): the own-tenant feed writer reads the switch on the void arm.
	{"tenants", "feed_corrections_from", map[string]string{"tappa_app": "S", "tappa_opdefiner": "SU", "tappa_feedwriter": "S"}},
	// 00124 (M17-05): the employee card's employment fields. employees hands tappa_app SELECT, INSERT and
	// UPDATE table-wide (00003), which the new columns fall under -- the card writes them
	// (internal/domain/tenant). No other role reads one: the feed writer's and the holding definer's
	// employees grants are column lists that do not name them, and the tap path never reads them.
	{"employees", "hire_date", map[string]string{"tappa_app": "SIU"}},
	{"employees", "termination_date", map[string]string{"tappa_app": "SIU"}},
	{"employees", "employment_type", map[string]string{"tappa_app": "SIU"}},
	{"employees", "registration_status", map[string]string{"tappa_app": "SIU"}},
	{"employees", "fixed_hours", map[string]string{"tappa_app": "SIU"}},
	{"employees", "standard_hours_per_day", map[string]string{"tappa_app": "SIU"}},
	{"employees", "position_id", map[string]string{"tappa_app": "SIU"}},
	{"employees", "company_label_id", map[string]string{"tappa_app": "SIU"}},
	{"employees", "default_pay_type", map[string]string{"tappa_app": "SIU"}},
	// 00129 (M17-49, ADR 0037 §4): the link to the same person's panel login. The same table-wide grant covers it
	// (ADR 0037 §4 chose no column list; the two writers are pinned in the binary, M17-51) and no other role
	// reaches it -- 00129's Up asserts both.
	{"employees", "admin_user_id", map[string]string{"tappa_app": "SIU"}},
	// 00139/00140 (M17-07, user decision 2026-12-19): the returned mark. The same table-wide grant covers it -- the
	// guard is 00139's trigger, not a column list -- and the operator's billing read is the one other reader (00140).
	{"employees", "returned_at", map[string]string{"tappa_app": "SIU", "tappa_opdefiner": "S"}},
	// 00181 (Q13 S6): the anonymisation marker. The same table-wide grant covers it (no column list -- 00181's head);
	// its one writer is AnonymiseEmployee, and no other role reads it.
	{"employees", "anonymised_at", map[string]string{"tappa_app": "SIU"}},
	// 00182 (M16-51, ADR 0051 §2.8): the owner's app sign-in switch -- the same column-by-column UPDATE
	// (the registration switches a new business on with it) -- and tappa_resolver reads it, the two staff
	// resolvers' filter. employees and employee_invites hand tappa_app table-level SELECT/INSERT(/UPDATE)
	// (00003, 00009), which the other two new columns fall under: M16-52's deletion request writes
	// app_signin_revoked_at, its password invitation names origin. tappa_resolver reads both (the
	// resolvers' filters).
	{"tenants", "staff_password_signin", map[string]string{"tappa_app": "SU", "tappa_resolver": "S"}},
	{"employees", "app_signin_revoked_at", map[string]string{"tappa_app": "SIU", "tappa_resolver": "S"}},
	{"employee_invites", "origin", map[string]string{"tappa_app": "SI", "tappa_resolver": "S"}},
	// 00064 (M15-02, ADR 0032 §A.5): the frozen business day of a tap. transactions' table-level
	// SELECT and INSERT (00005), nothing else: written once by the tap's INSERT, never updated (§4.3).
	// Neither feed writer reads it -- the punch event and the site projection carry no business day.
	{"transactions", "business_day_start", map[string]string{"tappa_app": "SI"}},
	// 00065 (M15-09, ADR 0032 §B.4): who chose a tap's direction. transactions' table-level SELECT
	// and INSERT (00005), nothing else: written once by the tap's INSERT, never updated (§4.3).
	// 00067 (M15-13, ADR 0032 §B.6): and both feed writers READ it -- the approval arms of punch_feed
	// and holding_feed read the approved row by its key (an ok tap's arm reads NEW, which needs no
	// privilege); nothing else of theirs on it.
	{"transactions", "direction_source", map[string]string{"tappa_app": "SI", "tappa_feedwriter": "S", "tappa_holdingdefiner": "S"}},
	// 00095 (T152, ADR 0042): the shift a tap was judged against. tappa_app reads them through its
	// table-level SELECT (00005) and inserts them by name (00095's column GRANT -- ADR 0038's rule),
	// never updates them (§4.3). Neither feed writer reads them: the punch event and the site
	// projection carry no shift.
	{"transactions", "shift_source", map[string]string{"tappa_app": "SI"}},
	{"transactions", "shift_start", map[string]string{"tappa_app": "SI"}},
	{"transactions", "shift_end", map[string]string{"tappa_app": "SI"}},
	{"transactions", "shift_overnight", map[string]string{"tappa_app": "SI"}},
	{"transactions", "shift_timezone", map[string]string{"tappa_app": "SI"}},
	// 00109 (M16-04, ADR 0045 §2.4): which client wrote a tap. tappa_app reads it through its
	// table-level SELECT (00005) and inserts it by name (00109's column GRANT -- ADR 0038's rule),
	// never updates it (§4.3). Neither feed writer reads it: the punch event, /v1 and the site
	// projection carry no client (the card: carrying it there is a separate decision).
	{"transactions", "client", map[string]string{"tappa_app": "SI"}},
	// 00069 (M14-03, ADR 0031 §5.1): the membership's link to an identity. admin_users hands
	// tappa_app SELECT column by column from 00069 on (the table-level SELECT of 00006 is gone --
	// S9) and INSERT / UPDATE column by column since 00017, none of which names a new column: it
	// READS identity_id (the switch's rate bucket, ADR 0031 §6's named residue) and nothing else;
	// linked_via, linked_at and unlinked_at it neither reads (R16) nor writes. The writers are the
	// identity definer's functions (M14-04 onwards), which grant themselves the columns.
	// 00071 (M14-04, ADR 0031 §5.2, T6) and 00072 (M14-05): tappa_resolver reads identity_id and
	// unlinked_at (resolve_identity_by_email's has_active_membership; resolve_admin_by_email's new
	// column and filter); tappa_identitydefiner reads them (the session functions find the person and
	// refuse a refused row) and, from 00072, writes the link (link, unlink, relink).
	// 00077 (M14-15, ADR 0031 §5.2's matrix): the invitation's acceptance births the membership row, so
	// tappa_identitydefiner INSERTs identity_id, linked_via and linked_at (with the five older columns
	// the matrix names); unlinked_at is never inserted (a new row is not refused).
	// 00078 (M14-17) RESTATES it for the owner row identity_claim_signup writes (00077 owns the shared
	// grant; 00078's Down keeps it while an invite function exists).
	{"admin_users", "identity_id", map[string]string{"tappa_app": "S", "tappa_resolver": "S", "tappa_identitydefiner": "SIU"}},
	{"admin_users", "linked_via", map[string]string{"tappa_identitydefiner": "SIU"}},
	{"admin_users", "linked_at", map[string]string{"tappa_identitydefiner": "SIU"}},
	{"admin_users", "unlinked_at", map[string]string{"tappa_resolver": "S", "tappa_identitydefiner": "SU"}},
	// 00122 (M17-03, ADR 0052 Ç1): the membership's scope mode and generation. tappa_app reads both (the
	// one reader) and writes the mode alone, by name (admin_users has no table-level privilege for it --
	// 00017, 00069); the generation's one writer is the mode trigger. No INSERT: a new membership takes the
	// DEFAULT. The identity definer revives a row without naming either (the trigger changes NEW, which
	// takes no privilege) -- ADR 0031's matrix does not widen; no resolver reads them.
	{"admin_users", "scope_mode", map[string]string{"tappa_app": "SU"}},
	{"admin_users", "scope_gen", map[string]string{"tappa_app": "S"}},
	// 00069 (M14-03, R15): the instant of the session's password proof. admin_sessions hands
	// tappa_app SELECT table-wide (00006) and UPDATE only on last_used_at and revoked_at (00011):
	// never on this one. 00071 (M14-04, the orchestrator's decision on M14-03's audit) narrows
	// tappa_app's INSERT from the table to (id, tenant_id, admin_user_id, token_hash): the
	// application can no longer CHOOSE a session's proof -- CreateAdminSession named three columns
	// and took the DEFAULT now(); 00087 (T187's contract, ADR 0036) took tappa_app's INSERT on
	// admin_sessions altogether, which changes no cell here. tappa_identitydefiner reads it (the switch copies it
	// from the old session's row; 00072's freshness checks) and writes it at birth (the login's
	// now(), the switch's copy). 00085 (T183, ADR 0035): tappa_resolver reads it -- the panel resolver
	// reports a session ended 12 hours after its proof; it never returns the column.
	{"admin_sessions", "authenticated_at", map[string]string{"tappa_app": "S", "tappa_identitydefiner": "SI", "tappa_resolver": "S"}},
}

// m11FunctionACL is one function's owner, SECURITY DEFINER flag and EXACT EXECUTE grantees
// (sorted, "PUBLIC" for the pseudo-role).
type m11FunctionACL struct {
	owner   string
	definer bool
	execute string
}

var m11Functions = map[string]m11FunctionACL{
	// 00037 (K-21): a trigger function -- EXECUTE in the owner alone (nobody calls it; a
	// trigger fires without an EXECUTE check), and its body asserts its table
	// (TestM11Catalog_EveryNewTableMatchesTheMatrixUnderArwd's binding arm).
	"tappa_employees_touch_updated_at()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00039 (K-22): op_* of ADR 0021's class.
	"op_enable_tenant_api(text,uuid,text)": {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_disable_tenant_api(text,uuid)":     {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	// 00063 (M10 OP-15): op_* of ADR 0021's class -- the suspension's two writes.
	"op_suspend_tenant(text,uuid,text)": {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_reinstate_tenant(text,uuid)":    {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	// 00041 (M11 API-1a, ADR 0027 §2): the closed list's two members born here. holding_peer is
	// SECURITY INVOKER and EXECUTE in its owner alone; the timezone lock is a trigger function,
	// EXECUTE in its owner alone (HoldingCatalog_TheFunctionsAndTheirExactSignatures pins them
	// further).
	"holding_peer(uuid,uuid,text)": {owner: "tappa_holdingdefiner", execute: "tappa_holdingdefiner"},
	"holding_timezone_lock()":      {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_holdingdefiner"},
	// 00042 (M11 API-1a): op_* of ADR 0021's class.
	"op_create_holding(text,text)":                {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_add_holding_member(text,uuid,uuid)":       {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_remove_holding_member(text,uuid,uuid)":    {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_read_holdings(text,text,integer,integer)": {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	// 00043 (M11 API-1b, ADR 0027 §2): the tap path's three callables -- EXECUTE to tappa_app
	// alone -- and the site gate, a trigger function, EXECUTE in its owner alone.
	"holding_tap_site(character)":                    {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_app,tappa_holdingdefiner"},
	"holding_advance_tag_counter(character,integer)": {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_app,tappa_holdingdefiner"},
	"holding_logo(character,text)":                   {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_app,tappa_holdingdefiner"},
	"holding_site_gate()":                            {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_holdingdefiner"},
	// 00046 (M11 API-1c): the projection half of the one holding trigger -- EXECUTE in its owner
	// alone; 00047: a peer's venues -- EXECUTE to tappa_app alone.
	"holding_feed()":               {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_holdingdefiner"},
	"holding_site_locations(uuid)": {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_app,tappa_holdingdefiner"},
	// 00055 (M11 API-8): a peer's employees -- EXECUTE to tappa_app alone.
	"holding_directory(timestamp with time zone,uuid)": {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_app,tappa_holdingdefiner"},
	// 00060 (T124, ADR 0027 §2): holding_peer's set form -- the pair form's shape, SECURITY INVOKER and
	// EXECUTE in its owner alone.
	"holding_peer(uuid,text)": {owner: "tappa_holdingdefiner", execute: "tappa_holdingdefiner"},
	// 00062 (GRP-1, ADR 0027 §2): holding_peer's roster form -- the same shape -- and holding_group,
	// a callable: EXECUTE to tappa_app alone.
	"holding_peer(uuid)": {owner: "tappa_holdingdefiner", execute: "tappa_holdingdefiner"},
	"holding_group()":    {owner: "tappa_holdingdefiner", definer: true, execute: "tappa_app,tappa_holdingdefiner"},
	// 00058 (T130): settled_at's one writer, a trigger function -- EXECUTE in its owner alone,
	// SECURITY INVOKER (it only sets NEW), its body asserting its table (webhookretention_test.go's
	// TestWebhookRetention_TheClockIsTheDatabases binds it elsewhere).
	"webhook_delivery_settle()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00048/00049 (M11 API-2, ADR 0028 §4): the own-tenant feed's two trigger functions -- EXECUTE in
	// their owner alone, bodies asserting TG_RELID (FeedTriggers_RefuseVerbsUnderArwdAndTempTableBinding).
	"feed_open_counter()": {owner: "tappa_feedwriter", definer: true, execute: "tappa_feedwriter"},
	"punch_feed()":        {owner: "tappa_feedwriter", definer: true, execute: "tappa_feedwriter"},
	// 00051 (M11 API-3, ADR 0028 §3): the seventh resolver -- ADR 0002 md.7's shape, EXECUTE to
	// tappa_app alone -- and the one-way revocation's trigger function, EXECUTE in its owner alone.
	"resolve_api_key_by_hash(text)":    {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"api_keys_revocation_is_one_way()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00064 (M15-02, ADR 0032 §A.6): the checkout classification -- IMMUTABLE, SECURITY INVOKER, it
	// reads no table (its callers find P, I and W), so its owner is the migration role and its reach
	// is nothing but its arguments. EXECUTE to tappa_app alone, whose queries call it (M15-05).
	"tappa_checkout_class(timestamp with time zone,boolean,boolean,boolean,timestamp with time zone,timestamp with time zone)": {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	// 00068 (M15-15, ADR 0032 §C.2-§C.3): the two claim tables' BEFORE INSERT checks -- SECURITY
	// INVOKER trigger functions (00005's tappa_check_transaction_review shape), EXECUTE in their
	// owner alone, bodies asserting TG_RELID.
	"tappa_check_punch_claim()":          {owner: "tappa_owner", execute: "tappa_owner"},
	"tappa_check_punch_claim_decision()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00069 (M14-03, ADR 0031 §5.1): the linked-row trigger function -- SECURITY INVOKER, NEVER
	// definer (its test is current_user, which a definer body would read as its owner), EXECUTE in
	// its owner alone, its body asserting TG_RELID (adminidentity_test.go binds it elsewhere).
	"admin_users_guard_identity_credentials()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00099 (T59 security review ORTA-2): tap sessions' one-way revocation -- SECURITY INVOKER trigger
	// function, EXECUTE in its owner alone, body asserting TG_RELID (00051's api_keys shape).
	"sessions_revocation_is_one_way()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00100 (T76 step 3): tags' born-in-stock BEFORE INSERT check -- SECURITY INVOKER trigger
	// function, EXECUTE in its owner alone, body asserting TG_RELID (00099's shape).
	"tappa_forbid_birth_outside_stock()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00108 (M16-03, ADR 0045 §2.3): the device resolver -- ADR 0002 md.7's shape, EXECUTE to tappa_app
	// alone -- and the two one-way trigger functions (00099's shape), EXECUTE in their owner alone,
	// bodies asserting TG_RELID (appdevices_test.go binds them elsewhere).
	"resolve_app_device_by_id(uuid)":              {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"app_devices_revocation_is_one_way()":         {owner: "tappa_owner", execute: "tappa_owner"},
	"app_request_nonces_consumption_is_one_way()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00111 (M16-19, ADR 0045 §2.5): the three live QR screen resolvers -- ADR 0002 md.7's shape,
	// EXECUTE to tappa_app alone (TestLiveQRDisplaysCatalog measures the five) -- and the one-way
	// trigger function, EXECUTE in its owner alone, body asserting TG_RELID.
	"resolve_live_qr_display_by_pairing_code_hash(text)": {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"resolve_live_qr_display_by_session_hash(text)":      {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"resolve_live_qr_display_by_id(uuid)":                {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"live_qr_displays_state_is_one_way()":                {owner: "tappa_owner", execute: "tappa_owner"},
	// 00115 (M16-23): the activation request's one-way trigger function, EXECUTE in its owner alone,
	// body asserting TG_RELID.
	"activation_requests_state_is_one_way()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00122 (M17-03, ADR 0052 Ç1): the mode trigger on admin_users and the generation trigger on
	// admin_user_scopes -- SECURITY INVOKER trigger functions (they change NEW; the second reads the
	// manager's row as the writer, under RLS), EXECUTE in their owner alone, bodies asserting TG_RELID.
	"admin_users_scope_mode_follows_role()":   {owner: "tappa_owner", execute: "tappa_owner"},
	"admin_user_scopes_take_the_generation()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00126 (M17-05): the two scope-widening arms -- SECURITY INVOKER trigger functions (they read the
	// actor marker and call resolve_admin_owners_by_tenant as the writer), EXECUTE in their owner alone,
	// bodies asserting TG_RELID.
	"admin_users_widening_needs_an_owner()": {owner: "tappa_owner", execute: "tappa_owner"},
	"admin_user_scopes_need_an_owner()":     {owner: "tappa_owner", execute: "tappa_owner"},
	// 00127 (M17-08): the unit history's actor check -- a SECURITY INVOKER trigger function (it reads the
	// actor marker and no table), EXECUTE in its owner alone, body asserting TG_RELID.
	"employee_unit_assignments_name_the_actor()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00128 (M17-10): the preferences' clock -- a SECURITY INVOKER trigger function (it writes NEW.updated_at
	// and reads no table), EXECUTE in its owner alone, body asserting TG_RELID.
	"admin_preferences_stamp_updated_at()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00132 (M17-49, ADR 0037 T148-1): the link's trail on employees (it writes the tenant's own audit_log as the
	// writer) and the self-card belt on employees and on employee_pay_periods (they read the actor marker, the
	// row's link and the actor's role as the writer) -- SECURITY INVOKER trigger functions, EXECUTE in their
	// owner alone, bodies asserting TG_RELID.
	"employees_record_the_manager_link()":      {owner: "tappa_owner", execute: "tappa_owner"},
	"employees_belt_the_own_card()":            {owner: "tappa_owner", execute: "tappa_owner"},
	"employee_pay_periods_belt_the_own_card()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00135 (M17-51, ADR 0037 T148-4): the link's owner arm on employees -- a SECURITY INVOKER trigger function (it
	// reads the actor marker and calls resolve_admin_owners_by_tenant as the writer), EXECUTE in its owner alone,
	// body asserting TG_RELID.
	"employees_the_link_needs_an_owner()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00137 (M17-07, ADR 0052 K3): the archive's safety net on employees -- a SECURITY INVOKER trigger function (it
	// reads the business's zone, the actor marker and the actor's role as the writer), EXECUTE in its owner alone,
	// body asserting TG_RELID.
	"employees_archive_safety_net()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00139 (M17-07, user decision 2026-12-19): the returned mark's guard on employees -- a SECURITY INVOKER trigger
	// function, EXECUTE in its owner alone, body asserting TG_RELID.
	"employees_keep_the_returned_mark()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00141 (M17-07, security round 3): the mark's other direction -- leaving 'deactivated' needs it. The same shape.
	"employees_require_the_returned_mark()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00181 (Q13 S6, security delta LOW-1): the anonymisation's mark is never cleared or changed -- 00139's shape.
	"employees_keep_the_anonymised_mark()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00188 (Q13): an anonymised row's address and reference only move toward the anonymised state -- 00181's shape.
	"employees_keep_the_anonymised_identifiers_cleared()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00142 (M17-12): the shift plan's belts -- SECURITY INVOKER trigger functions (the actor reads the marker; the
	// lock reads the row, the business's zone and calls tappa_local_day_start as the writer; the child's fit and the
	// created entry read the log and the plan as the writer), EXECUTE in their owner alone, bodies asserting TG_RELID.
	// tappa_local_day_start is workweek.StartOfDay in SQL: STABLE, INVOKER, it reads no table; EXECUTE to tappa_app,
	// whose lock trigger calls it as the writer.
	"tappa_local_day_start(date,text)":       {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	"shift_plan_names_the_actor()":           {owner: "tappa_owner", execute: "tappa_owner"},
	"shift_plan_week_is_open()":              {owner: "tappa_owner", execute: "tappa_owner"},
	"shift_log_child_fits_its_parent()":      {owner: "tappa_owner", execute: "tappa_owner"},
	"planned_shifts_carry_a_created_entry()": {owner: "tappa_owner", execute: "tappa_owner"},
	"shift_templates_stamp_the_deletion()":   {owner: "tappa_owner", execute: "tappa_owner"},
	// 00178 (M17-44b): the closure's belt -- a SECURITY INVOKER trigger function (it reads the business's connection
	// mark as the writer), EXECUTE in its owner alone, body asserting TG_WHEN, TG_LEVEL, TG_OP and TG_RELID.
	"shift_plan_follows_the_connection()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00144 (M17-20): the leave belts -- SECURITY INVOKER trigger functions (they read the marker, the record, its
	// steps, the person's link, the writer's membership, the business's zone and the owners as the writer), EXECUTE in
	// their owner alone, bodies asserting TG_WHEN, TG_OP and TG_RELID.
	"leave_names_the_actor()":                        {owner: "tappa_owner", execute: "tappa_owner"},
	"leave_steps_follow_the_lifecycle()":             {owner: "tappa_owner", execute: "tappa_owner"},
	"leave_one_live_record_a_day()":                  {owner: "tappa_owner", execute: "tappa_owner"},
	"leave_plan_entry_fits()":                        {owner: "tappa_owner", execute: "tappa_owner"},
	"leave_plan_week_is_open()":                      {owner: "tappa_owner", execute: "tappa_owner"},
	"leave_records_writer_may_decide()":              {owner: "tappa_owner", execute: "tappa_owner"},
	"leave_steps_writer_may_decide()":                {owner: "tappa_owner", execute: "tappa_owner"},
	"annual_leave_entitlements_stamp_the_deletion()": {owner: "tappa_owner", execute: "tappa_owner"},
	"annual_leave_entitlements_not_on_own_row()":     {owner: "tappa_owner", execute: "tappa_owner"},
	"public_holidays_keep_their_day()":               {owner: "tappa_owner", execute: "tappa_owner"},
	// 00161 (M17-31): the week lock's belt -- six SECURITY INVOKER helpers the trigger functions call as the writer
	// (EXECUTE to tappa_app: the home unit, the declaration, one unit-week, a punch's and a day's weeks, the coarse
	// business-day set) and six SECURITY INVOKER trigger functions, EXECUTE in their owner alone, bodies asserting
	// TG_WHEN, TG_OP and TG_RELID.
	"tappa_hr_home_unit(uuid,uuid,date)":                      {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	"tappa_hr_declared(uuid,uuid,date)":                       {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	"tappa_hr_unit_week_open(uuid,uuid,uuid,date,boolean)":    {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	"tappa_hr_week_open(uuid,uuid,timestamp with time zone)":  {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	"tappa_hr_week_open(uuid,uuid,date)":                      {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	"tappa_hr_weeks_open_from(uuid,text,uuid,uuid,uuid,date)": {owner: "tappa_owner", execute: "tappa_app,tappa_owner"},
	"work_week_locks_belt()":                                  {owner: "tappa_owner", execute: "tappa_owner"},
	"work_week_lock_snapshot_sealed()":                        {owner: "tappa_owner", execute: "tappa_owner"},
	"tappa_hr_punch_week_is_open()":                           {owner: "tappa_owner", execute: "tappa_owner"},
	"tappa_hr_leave_week_is_open()":                           {owner: "tappa_owner", execute: "tappa_owner"},
	"tappa_hr_unit_assignment_week_is_open()":                 {owner: "tappa_owner", execute: "tappa_owner"},
	"tappa_hr_day_cutoff_weeks_are_open()":                    {owner: "tappa_owner", execute: "tappa_owner"},
	// 00147 (M17-29): the void's belt -- a SECURITY INVOKER trigger function (it reads the marker, the record, the
	// person's link and the writer's membership as the writer), EXECUTE in its owner alone, body asserting TG_WHEN,
	// TG_LEVEL, TG_OP and TG_RELID.
	"transaction_voids_belt()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00179 (M17-54): the connected system's belts -- SECURITY INVOKER trigger functions (they read the mark, a venue's
	// ref and a pay period's person as the writer), EXECUTE in their owner alone, bodies asserting TG_WHEN, TG_LEVEL,
	// TG_OP and TG_RELID.
	"employees_follow_the_connected_system()":            {owner: "tappa_owner", execute: "tappa_owner"},
	"employee_pay_periods_follow_the_connected_system()": {owner: "tappa_owner", execute: "tappa_owner"},
	"locations_follow_the_connected_system()":            {owner: "tappa_owner", execute: "tappa_owner"},
	// 00160 (M17-28): the business day's belts -- SECURITY INVOKER trigger functions (the actor reads the marker and no
	// table; the own-row belt reads the person's link and the writer's role as the writer), EXECUTE in their owner
	// alone, bodies asserting TG_WHEN, TG_OP and TG_RELID.
	"day_cutoff_names_the_actor()": {owner: "tappa_owner", execute: "tappa_owner"},
	"day_cutoff_not_on_own_row()":  {owner: "tappa_owner", execute: "tappa_owner"},
	// 00133 (M17-49): the manual record's check on transactions (WHEN channel = 'manual') -- a SECURITY INVOKER
	// trigger function that reads the record's link and its writer's membership as the writer, EXECUTE in its
	// owner alone, body asserting TG_RELID and the channel.
	"tappa_check_manual_transaction()": {owner: "tappa_owner", execute: "tappa_owner"},
	// 00185 (M16-55, ADR 0051 §2.9.4, §2.9.6): the business deletion request's one-way trigger function
	// (EXECUTE in its owner alone) and the four operator functions (EXECUTE to tappa_operator).
	"business_deletion_requests_state_is_one_way()": {owner: "tappa_owner", execute: "tappa_owner"},
	"op_read_deletion_requests(text,text)":          {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_approve_business_deletion(text,uuid,uuid)":  {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_cancel_business_deletion(text,uuid,uuid)":   {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_renotify_business_deletion(text,uuid,uuid)": {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	// 00186 (Q13-S3, ADR 0051 §2.9.8): the identity side of a business's erasure -- CLAUDE.md §4.5 (3)'s fifth
	// named exception, EXECUTE tappa_app alone (and the owner).
	"identity_erase_member(uuid,uuid)":    {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_erase_tenant_invites(uuid)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00071 (M14-04, ADR 0031 §5.2): the identity resolver (md.7's shape, tappa_resolver's) and the
	// first four of the closed identity_* list -- EXECUTE to tappa_app alone
	// (identitycatalog_test.go pins the signatures; identity_reconcile, M14-06b, is the one whose
	// EXECUTE is tappa_owner's).
	"resolve_identity_by_email(citext)":          {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"identity_open_session(uuid,uuid,text,text)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00086 (T187, ADR 0036): the single-row panel session's birth.
	"identity_open_row_session(uuid,uuid,text,text,text)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_memberships(text)":                          {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_switch_session(text,uuid,text)":             {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_revoke_sessions(text,boolean)":              {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00072 (M14-05, ADR 0031 §5.2): eleven identity_* writers owned by tappa_identitydefiner and two
	// md.7 token resolvers owned by tappa_resolver -- SECURITY DEFINER, EXECUTE tappa_app alone (and
	// the owner). identitypassword_test.go pins their signatures, search_path and bodies further.
	"resolve_identity_reset_by_token_hash(text)":        {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"resolve_identity_verification_by_token_hash(text)": {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"identity_password_for_session(text)":               {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_set_password(text,text)":                  {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_consume_row_reset(text,text)":             {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_consume_reset(text,text)":                 {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_link_legacy(text,text)":                   {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_link_by_email(text,text)":                 {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_unlink_backfilled(text,uuid)":             {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_relink_refused(text,uuid)":                {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_request_verification(text,text,text)":     {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_verify_email(text,text)":                  {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_record_failed_login(uuid,text)":           {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_sweep_events()":                           {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00102 (T173 EC-1, S-1): the recipient argument (DROP + CREATE).
	"identity_open_reset(uuid,text,timestamp with time zone,text)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00102 (T173 EC-1, ADR 0044 §5.3): the sign-in address change's three functions.
	"identity_request_email_change(text,text,text,citext)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_change_email(text,text,text)":                {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_revert_email_change(text)":                   {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_withdraw_reset(text)":                        {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00074 (M14-08, ADR 0031 §5.2 named exception 2): the registration's dual-write. EXECUTE
	// tappa_app (and the owner) until M14-19 (00083, S18) took it away -- no binary calls it since
	// M14-17 -- so the owner alone; contract B drops it.
	"identity_create_for_signup(uuid,uuid)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_identitydefiner"},
	// 00079 (M14-18, ADR 0031 §5.2's 2026-10-27 note): the confirmation window's reader and "Keep all".
	"identity_confirm_window(text)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_keep_all(text)":       {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00077 (M14-15, ADR 0031 §5.2): the invitation's md.7 resolver (tappa_resolver's) and its two
	// acceptances -- keyed by the invitation token (and a live session) -- EXECUTE tappa_app alone.
	"resolve_admin_invite_by_token_hash(text)": {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	// 00081 (M14-16b, ADR 0031 §5.2's 2026-10-27 note): the business's owners who can still get a session,
	// for the panel's last-owner rule -- read-only, answering only for the caller's own tenant context.
	"resolve_admin_owners_by_tenant(uuid)":  {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"identity_accept_invite(text,text)":     {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_accept_invite_new(text,text)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00078 (M14-17, ADR 0031 §5.10): the verified registration -- the md.7 resolver of a draft and the
	// definer's open, claim and sweep.
	"resolve_signup_claim_by_token_hash(text)":                                    {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"identity_open_signup_claim(text,citext,jsonb,text,timestamp with time zone)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00080 (M14-17b): identity_claim_signup's fourth argument (p_verified_digest), DROP + CREATE, restated.
	"identity_claim_signup(text,uuid,text,text)": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	"identity_sweep_signup_claims()":             {owner: "tappa_identitydefiner", definer: true, execute: "tappa_app,tappa_identitydefiner"},
	// 00082 (M14-06b, ADR 0031 §5.2, ONAY note 1): the maintenance function -- the closed list's one
	// EXECUTE that is not tappa_app's: tappa_owner alone (the migration calls it, the runbook calls it
	// again before M14-19, contract B drops it).
	"identity_reconcile()": {owner: "tappa_identitydefiner", definer: true, execute: "tappa_identitydefiner,tappa_owner"},
	// 00097 (T27, ADR 0043): the plan-change trigger function -- SECURITY INVOKER (the row is written
	// with the privilege of whoever changed the plan), EXECUTE in its owner alone, its body asserting
	// TG_RELID -- and the reader of the plan in force, SECURITY INVOKER over three columns of
	// tenant_plan_history: EXECUTE to tappa_app (the panel's preview and close) and, since 00098, to
	// tappa_opdefiner (op_read_tenant_billing).
	"tappa_record_plan_change()":                              {owner: "tappa_owner", execute: "tappa_owner"},
	"tappa_plan_in_force(uuid,timestamp with time zone,text)": {owner: "tappa_owner", execute: "tappa_app,tappa_opdefiner,tappa_owner"},
	// 00104 (issue #37, ADR 0047 §12, §14.2): the four one-way trigger functions -- SECURITY INVOKER,
	// EXECUTE in their owner alone, each body asserting its TG_RELID and event.
	"oauth_clients_disabling_is_one_way()": {owner: "tappa_owner", execute: "tappa_owner"},
	"oauth_grants_revocation_is_one_way()": {owner: "tappa_owner", execute: "tappa_owner"},
	"oauth_codes_spending_is_one_way()":    {owner: "tappa_owner", execute: "tappa_owner"},
	"oauth_tokens_state_is_one_way()":      {owner: "tappa_owner", execute: "tappa_owner"},
	// 00105 (issue #37, ADR 0047 §14.3, ADR 0002 md.7): the three resolvers -- tappa_resolver's,
	// EXECUTE to tappa_app alone.
	"resolve_oauth_client(uuid,text)":   {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"resolve_oauth_code_by_hash(text)":  {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"resolve_oauth_token_by_hash(text)": {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	// 00107 (issue #37, ADR 0047 §10.2): the registry's op_* of ADR 0021's class.
	"op_register_oauth_client(text,text,text[],text[],text,text)": {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_rotate_oauth_client_secret(text,uuid,text,text)":          {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_set_oauth_client_redirects(text,uuid,text[])":             {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_set_oauth_client_scopes(text,uuid,text[])":                {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_disable_oauth_client(text,uuid)":                          {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_read_oauth_clients(text,text,integer,integer)":            {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	// 00166 (M17-42): the connected business's two op_* of ADR 0021's class.
	"op_set_rms_connected(text,uuid,boolean)":    {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	"op_set_feed_corrections(text,uuid,boolean)": {owner: "tappa_opdefiner", definer: true, execute: "tappa_opdefiner,tappa_operator"},
	// 00182 (M16-51, ADR 0051 §2.3.3, §2.4.2, ADR 0002 md.7): the two staff resolvers -- tappa_resolver's,
	// EXECUTE to tappa_app alone.
	"resolve_staff_password_targets(citext,uuid[],boolean)":  {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
	"resolve_staff_signin_candidates(citext,uuid[],boolean)": {owner: "tappa_resolver", definer: true, execute: "tappa_app,tappa_resolver"},
}

// m11DefaultACLStatement is production's pg_default_acl, which m11DefaultACLInit gives every
// fresh development and CI volume before the first migration -- so the catalogue below is the
// one production builds. The test holds the file to this text.
const m11DefaultACLStatement = `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO tappa_app`

// m11DefaultACLInit is the init script that runs m11DefaultACLStatement on an empty PGDATA.
const m11DefaultACLInit = "scripts/db-init/03-dev-production-default-acl.sql"

// m11Witness is the catalogue test's premise, read by m11ArwdWitness.
type m11Witness struct {
	// wide: the default ACL tappa_owner's new tables in public get hands tappa_app UPDATE and
	// DELETE -- production's `arwd`, not 01-roles.sql's narrow `ar`.
	wide bool
	// beforeTheChain: that default was last written BEFORE goose recorded its first ledger row,
	// i.e. before the first migration ran -- so every table of the chain was born under it.
	beforeTheChain bool
	why            string
}

// m11ArwdWitness reads the witness of `arwd` from two facts a REVOKE on a table cannot move
// (migration 00040, M11 API-1a). Until 00040 the witness was tappa_app's UPDATE and DELETE on
// goose_db_version -- the table goose creates before the first migration, under whatever
// default the database had then; 00040 takes every privilege on the ledger away from tappa_app
// (INSERT alone let a stolen application credential mark a future migration as applied), so
// that table proves nothing any more. What it proved is read directly instead:
//
//   - pg_default_acl's row for tappa_owner's tables in public grants tappa_app UPDATE and DELETE
//     (the default is wide), and
//   - that row's last write is OLDER than goose_db_version's first row: age(xmin) of the default's
//     catalogue row is larger than age(xmin) of the ledger's version-0 row, which goose inserts in
//     the transaction that creates the table. A default widened AFTER the chain ran (by hand, on
//     an old narrow volume) is a newer write than that row, and the tables born before it did
//     not get it -- the case the old witness caught, caught again.
//
// age() counts transactions back from the current one modulo the 2^31 horizon, so the order is
// sound on any database younger than two billion transactions -- every development and CI volume
// this test meets. TestM11Catalog_TheWitnessReadsTheDefaultAndItsOrder drives both halves.
func m11ArwdWitness(t *testing.T, ctx context.Context, q opQuerier) m11Witness {
	t.Helper()
	var (
		w                  m11Witness
		found              bool
		update, del        bool
		defaultAge, ledger *int64
	)
	if err := q.QueryRow(ctx, `
		SELECT count(*) > 0,
		       coalesce(bool_or(a.privilege_type = 'UPDATE' AND a.grantee = 'tappa_app'::regrole), false),
		       coalesce(bool_or(a.privilege_type = 'DELETE' AND a.grantee = 'tappa_app'::regrole), false),
		       max(age(d.xmin))::bigint
		  FROM pg_default_acl d
		  LEFT JOIN LATERAL aclexplode(d.defaclacl) AS a ON true
		 WHERE d.defaclrole = 'tappa_owner'::regrole
		   AND d.defaclnamespace = 'public'::regnamespace
		   AND d.defaclobjtype = 'r'`).Scan(&found, &update, &del, &defaultAge); err != nil {
		t.Fatalf("read the default ACL: %v", err)
	}
	if err := q.QueryRow(ctx, `SELECT age(g.xmin)::bigint FROM public.goose_db_version g ORDER BY g.id LIMIT 1`).Scan(&ledger); err != nil {
		t.Fatalf("read goose's first ledger row: %v", err)
	}
	w.wide = found && update && del
	w.beforeTheChain = defaultAge != nil && ledger != nil && *defaultAge > *ledger
	switch {
	case !found:
		w.why = "pg_default_acl holds no default for tappa_owner's tables in public"
	case !w.wide:
		w.why = fmt.Sprintf("the default for tappa_owner's tables in public gives tappa_app UPDATE=%v DELETE=%v (narrow)", update, del)
	case !w.beforeTheChain:
		w.why = "the wide default for tappa_owner's tables in public was written AFTER goose recorded its first ledger row " +
			"(age of the default's row is not larger than the ledger's), so the tables the chain created before it did not get it"
	}
	return w
}

// TestM11Catalog_TheWitnessReadsTheDefaultAndItsOrder drives m11ArwdWitness's two halves on
// this database, each inside a savepoint that is rolled back: a REVOKE of UPDATE and DELETE
// from the default turns `wide` false; the same default granted again (in this transaction,
// i.e. AFTER goose's first ledger row) keeps `wide` and turns `beforeTheChain` false -- the
// old volume widened by hand, which must not pass. The live answer is only reported (it is the
// catalogue test's to judge): a narrow volume must still be able to run this test.
func TestM11Catalog_TheWitnessReadsTheDefaultAndItsOrder(t *testing.T) {
	ctx, tx := opTx(t)
	live := m11ArwdWitness(t, ctx, tx)
	t.Logf("this database: wide=%v beforeTheChain=%v %s", live.wide, live.beforeTheChain, live.why)
	for _, c := range []struct {
		what       string
		stmts      []string
		wide, prev bool
	}{
		{"the default narrowed", []string{
			`ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public REVOKE UPDATE, DELETE ON TABLES FROM tappa_app`},
			false, false},
		{"the default widened after the chain", []string{
			`ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public REVOKE UPDATE, DELETE ON TABLES FROM tappa_app`,
			`ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO tappa_app`},
			true, false},
	} {
		sp, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range c.stmts {
			if _, err := sp.Exec(ctx, s); err != nil {
				t.Fatalf("%s: %v", c.what, err)
			}
		}
		if w := m11ArwdWitness(t, ctx, sp); w.wide != c.wide || w.beforeTheChain != c.prev || w.why == "" {
			t.Errorf("%s: witness wide=%v beforeTheChain=%v (%q), want wide=%v beforeTheChain=%v and a reason",
				c.what, w.wide, w.beforeTheChain, w.why, c.wide, c.prev)
		}
		if err := sp.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// TestM11Catalog_EveryNewTableMatchesTheMatrixUnderArwd is ADR 0028 §1's general catalogue
// test:
//
//   - PREMISE, the witness of `arwd` (m11ArwdWitness, since 00040): the default ACL hands
//     tappa_app UPDATE and DELETE on tappa_owner's new tables, and it was set before goose
//     recorded its first ledger row -- so the WHOLE migration chain ran under production's wide
//     default, and a REVOKE a new migration forgot shows up below as an extra verb. Under the
//     narrow default (`ar`, 01-roles.sql alone) the missing REVOKE would hide and this test
//     would be green for the wrong reason, so it does not judge there: red in CI, where every
//     volume is fresh and a narrow one is a broken build; SKIPPED elsewhere -- not a pass --,
//     where it is a volume built before m11DefaultACLInit existed, and says how to rebuild it;
//   - every relation, column, function and sequence the catalogue holds is either in the frozen
//     pre-M11 baseline or in the matrix -- a new one in neither is red;
//   - every table, column and function of the matrix holds EXACTLY its row, for every role
//     (column verbs by has_column_privilege, table verbs by has_table_privilege, EXECUTE by
//     aclexplode -- so PUBLIC is seen), and a new table has ENABLE + FORCE row level security and
//     a policy;
//   - the trigger function refuses to run bound to any other table (TG_RELID), and tappa_app
//     cannot even bind it (no EXECUTE).
func TestM11Catalog_EveryNewTableMatchesTheMatrixUnderArwd(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", m11DefaultACLInit))
	if err != nil {
		t.Fatalf("read %s: %v", m11DefaultACLInit, err)
	}
	var statements []string
	for _, line := range strings.Split(string(script), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			statements = append(statements, line)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(strings.Join(statements, " ")), " "), m11DefaultACLStatement+";") {
		t.Fatalf("%s does not run %s; -- the database this test judges is not built the way it says", m11DefaultACLInit, m11DefaultACLStatement)
	}

	ctx, tx := opTx(t)

	if w := m11ArwdWitness(t, ctx, tx); !w.wide || !w.beforeTheChain {
		// CI (GitHub Actions sets CI) builds every database on a fresh volume, so a narrow one there
		// is a broken build. Anywhere else it is a volume older than m11DefaultACLInit -- init runs on
		// an empty PGDATA only -- and red would fail `make check` on the database, not on a defect.
		report := t.Skipf
		if os.Getenv("CI") != "" {
			report = t.Fatalf
		}
		report("this database was NOT migrated under production's default ACL: %s. Under the narrow default a "+
			"forgotten REVOKE ALL is invisible, so this test proves nothing here -- THIS IS NOT A PASS. %s gives a "+
			"FRESH volume production's default: rebuild the compose database with `make db-reset`, or build any other "+
			"from an empty PGDATA with scripts/db-init mounted (or run, as tappa_owner, BEFORE its first migrate\n  %s;)",
			w.why, m11DefaultACLInit, m11DefaultACLStatement)
	}

	// The relations and their columns.
	rows, err := tx.Query(ctx, `
		SELECT c.relname, string_agg(a.attname, ',' ORDER BY a.attnum)
		  FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		 WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
		 GROUP BY c.relname ORDER BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	columns := map[string][]string{}
	for rows.Next() {
		var rel, cols string
		if err := rows.Scan(&rel, &cols); err != nil {
			t.Fatal(err)
		}
		columns[rel] = strings.Split(cols, ",")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(columns) < len(preM11Relations) {
		t.Fatalf("anti-vacuity: %d relations in public, the baseline alone is %d", len(columns), len(preM11Relations))
	}
	newColumn := map[string]bool{}
	for _, c := range m11Columns {
		newColumn[c.table+"."+c.column] = true
	}
	for rel, cols := range columns {
		base, isOld := preM11Columns[rel]
		_, isNew := m11Tables[rel]
		switch {
		case isOld && isNew:
			t.Errorf("%s is in the frozen baseline AND in the matrix", rel)
		case !isOld && !isNew:
			t.Errorf("%s is a table born after 00035 and is not in m11Tables: write its whole reach, role by role, "+
				"in the matrix (ADR 0028 §1) -- REVOKE ALL from tappa_app, then only the verbs and columns it needs", rel)
		case isOld:
			old := strings.Split(base, ",")
			for _, col := range cols {
				if !slices.Contains(old, col) && !newColumn[rel+"."+col] {
					t.Errorf("%s.%s is a column added after 00035 and is not in m11Columns: write each role's verbs on it", rel, col)
				}
			}
		}
	}
	for _, c := range m11Columns {
		if !slices.Contains(columns[c.table], c.column) {
			t.Errorf("m11Columns names %s.%s, which the database does not hold", c.table, c.column)
		}
	}

	// Each new table: every role's reach, and the RLS five.
	verbs := func(role, table string) m11TableACL {
		t.Helper()
		var acl m11TableACL
		acl.Select = opColumns(t, ctx, tx, role, table, "SELECT")
		acl.Insert = opColumns(t, ctx, tx, role, table, "INSERT")
		acl.Update = opColumns(t, ctx, tx, role, table, "UPDATE")
		if err := tx.QueryRow(ctx, `SELECT has_table_privilege($1, 'public.' || $2, 'DELETE'), has_table_privilege($1, 'public.' || $2, 'TRUNCATE'),
		                                   has_table_privilege($1, 'public.' || $2, 'REFERENCES'), has_table_privilege($1, 'public.' || $2, 'TRIGGER')`,
			role, table).Scan(&acl.Delete, &acl.Truncate, &acl.References, &acl.Trigger); err != nil {
			t.Fatalf("table privileges of %s on %s: %v", role, table, err)
		}
		return acl
	}
	for table, byRole := range m11Tables {
		for _, role := range m11Roles {
			if got, want := verbs(role, table), byRole[role]; got != want {
				t.Errorf("%s on %s holds %+v, want %+v", role, table, got, want)
			}
		}
		var enabled, forced bool
		if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = ('public.' || $1)::regclass`, table).
			Scan(&enabled, &forced); err != nil {
			t.Fatal(err)
		}
		policies := opInt(t, ctx, tx, `SELECT count(*) FROM pg_policy WHERE polrelid = ('public.' || $1)::regclass`, table)
		switch {
		case m11ScopelessTables[table] && (!enabled || !forced || policies != 0):
			t.Errorf("%s (tenant-scope-less): ENABLE=%v FORCE=%v and %d policies; want ENABLE, FORCE and NO policy (CLAUDE.md §6)", table, enabled, forced, policies)
		case !m11ScopelessTables[table] && (!enabled || !forced || policies == 0):
			t.Errorf("%s: ENABLE=%v FORCE=%v and a policy are all required (CLAUDE.md §6)", table, enabled, forced)
		}
	}

	// Each new column on an old table: every role's verbs.
	for _, c := range m11Columns {
		for _, role := range m11Roles {
			got := ""
			for _, v := range []struct{ letter, priv string }{{"S", "SELECT"}, {"I", "INSERT"}, {"U", "UPDATE"}} {
				var may bool
				if err := tx.QueryRow(ctx, `SELECT has_column_privilege($1, 'public.' || $2, $3, $4)`, role, c.table, c.column, v.priv).Scan(&may); err != nil {
					t.Fatalf("has_column_privilege(%s, %s.%s, %s): %v", role, c.table, c.column, v.priv, err)
				}
				if may {
					got += v.letter
				}
			}
			if want := c.verbs[role]; got != want {
				t.Errorf("%s on %s.%s holds %q, want %q", role, c.table, c.column, got, want)
			}
		}
	}

	// The functions: none outside the baseline and the matrix; each of the matrix exactly.
	fnRows, err := tx.Query(ctx, `
		SELECT p.oid::regprocedure::text, pg_get_userbyid(p.proowner), p.prosecdef,
		       coalesce((SELECT string_agg(CASE WHEN a.grantee = 0 THEN 'PUBLIC' ELSE pg_get_userbyid(a.grantee) END, ','
		                                    ORDER BY CASE WHEN a.grantee = 0 THEN 'PUBLIC' ELSE pg_get_userbyid(a.grantee) END)
		                   FROM aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) AS a
		                  WHERE a.privilege_type = 'EXECUTE'), '')
		  FROM pg_proc p
		 WHERE p.pronamespace = 'public'::regnamespace
		   AND NOT EXISTS (SELECT 1 FROM pg_depend d
		                    WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e')`)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for fnRows.Next() {
		var sig, owner, execute string
		var definer bool
		if err := fnRows.Scan(&sig, &owner, &definer, &execute); err != nil {
			t.Fatal(err)
		}
		seen[sig] = true
		want, isNew := m11Functions[sig]
		switch {
		case slices.Contains(preM11Functions, sig) && isNew:
			t.Errorf("%s is in the frozen baseline AND in the matrix", sig)
		case slices.Contains(preM11Functions, sig):
		case !isNew:
			t.Errorf("%s is a function born after 00035 and is not in m11Functions: REVOKE ALL ON FUNCTION ... FROM PUBLIC "+
				"and write its owner and its EXACT EXECUTE grantees in the matrix (ADR 0028 §1)", sig)
		default:
			got := m11FunctionACL{owner: owner, definer: definer, execute: execute}
			if got != want {
				t.Errorf("%s is %+v, want %+v", sig, got, want)
			}
		}
	}
	if err := fnRows.Err(); err != nil {
		t.Fatal(err)
	}
	for sig := range m11Functions {
		if !seen[sig] {
			t.Errorf("m11Functions names %s, which the database does not hold", sig)
		}
	}

	// Sequences: none new (a sequence carries the default `rU` a table REVOKE does not reach).
	var seqs []string
	sqRows, err := tx.Query(ctx, `SELECT relname FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind = 'S' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	seqs, err = pgx.CollectRows(sqRows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range seqs {
		if !slices.Contains(preM11Sequences, s) {
			t.Errorf("sequence %s is new; give it its own REVOKE ALL ON SEQUENCE and a row here", s)
		}
	}

	// The trigger function's binding: another table refuses at fire time (TG_RELID), and
	// tappa_app cannot bind it at all.
	for _, s := range []string{
		`CREATE TEMP TABLE zz_m11_touch (id int, updated_at timestamptz)`,
		`CREATE TRIGGER zz_m11_touch_bound BEFORE INSERT ON zz_m11_touch FOR EACH ROW EXECUTE FUNCTION public.tappa_employees_touch_updated_at()`,
	} {
		if _, err := tx.Exec(ctx, s); err != nil {
			t.Fatalf("bind the trigger function elsewhere: %v", err)
		}
	}
	opWant(t, opTry(t, ctx, tx, `INSERT INTO zz_m11_touch (id) VALUES (1)`), sqlstatePrerequisiteState,
		"the trigger function fired on a table that is not employees")
	opWant(t, opAs(t, ctx, tx, "tappa_app", func(sp pgx.Tx) error {
		if _, err := sp.Exec(ctx, `CREATE TEMP TABLE zz_m11_app (id int, updated_at timestamptz)`); err != nil {
			return err
		}
		_, err := sp.Exec(ctx, `CREATE TRIGGER zz_m11_app_bound BEFORE INSERT ON zz_m11_app FOR EACH ROW EXECUTE FUNCTION public.tappa_employees_touch_updated_at()`)
		return err
	}), sqlstateInsufficientPrivi, "tappa_app binding the trigger function to a table of its own")
}

// ----------------------------------------------------------- the fixtures --

// m11Tenant commits a tenant and one venue as tappa_app in its own context.
func m11Tenant(t *testing.T, d *DB) (tenantID, venue uuid.UUID) {
	t.Helper()
	tenantID, venue = uuid.New(), uuid.New()
	err := d.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO tenants (id, name, vat_number, business_type, structure)
		                          VALUES ($1, 'm11 fixture', $2, 'restaurant', 'multi')`, tenantID, "VAT-M11-"+tenantID.String()); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'm11 venue')`, venue, tenantID)
		return e
	})
	if err != nil {
		t.Fatalf("m11 tenant: %v", err)
	}
	return tenantID, venue
}

// m11Exec runs one statement as tappa_app in tenantID's context, committed.
func m11Exec(t *testing.T, d *DB, tenantID uuid.UUID, sql string, args ...any) error {
	t.Helper()
	return d.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
}

func m11Constraint(err error) (code, name string) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code, pg.ConstraintName
	}
	return "", ""
}

// ------------------------------------------------------------------ K-24 --

// TestEmployeeEmail_UniqueAmongActiveOnly is K-24 (ADR 0028 §9): the index keeps its NAME
// (internal/domain/tenant recognises the violation by it -- a refusal with a sentence on the
// panel, never a 500) and now counts LIVE rows only. Two live rows cannot share an address
// (whatever its case); a deactivated row's address can be taken by a new live row; two
// deactivated rows may share one; and a second live row still collides.
func TestEmployeeEmail_UniqueAmongActiveOnly(t *testing.T) {
	d := appDB(t)
	assertAppRole(t, d)
	var def string
	if err := d.pool.QueryRow(context.Background(),
		`SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND indexname = 'employees_tenant_email_key'`).Scan(&def); err != nil {
		t.Fatalf("the index employees_tenant_email_key is gone: %v", err)
	}
	if want := `CREATE UNIQUE INDEX employees_tenant_email_key ON public.employees USING btree (tenant_id, email) WHERE ((email IS NOT NULL) AND (status <> 'deactivated'::text))`; def != want {
		t.Errorf("employees_tenant_email_key is\n %s\nwant\n %s", def, want)
	}

	tenantID, venue := m11Tenant(t, d)
	address := "Maria." + strings.ToUpper(uuid.NewString()[:8]) + "@k24.example.test"
	hire := func(status, email string) (uuid.UUID, error) {
		id := uuid.New()
		return id, m11Exec(t, d, tenantID, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, email)
		                                    VALUES ($1, $2, $3, 'k24 person', $4, $5)`, id, tenantID, venue, status, email)
	}
	first, err := hire("active", address)
	if err != nil {
		t.Fatalf("the first live holder: %v", err)
	}
	_, err = hire("invited", strings.ToLower(address))
	if code, name := m11Constraint(err); code != "23505" || name != "employees_tenant_email_key" {
		t.Fatalf("a second LIVE row with the address (other case) answered %q on %q (%v), want 23505 on employees_tenant_email_key", code, name, err)
	}
	if err := m11Exec(t, d, tenantID, `UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE tenant_id = $1 AND id = $2`, tenantID, first); err != nil {
		t.Fatalf("deactivate the first holder: %v", err)
	}
	if _, err := hire("invited", address); err != nil {
		t.Fatalf("a re-hire with the address of a DEACTIVATED row was refused: %v", err)
	}
	if _, err := hire("deactivated", address); err != nil {
		t.Errorf("a second deactivated row with the address was refused: %v", err)
	}
	_, err = hire("active", address)
	if code, name := m11Constraint(err); code != "23505" || name != "employees_tenant_email_key" {
		t.Errorf("a second LIVE row beside the re-hire answered %q on %q (%v), want the named 23505", code, name, err)
	}
	// And through the panel's own address write: moving the re-hire's address onto a live
	// colleague is the named refusal.
	colleague, err := hire("active", "other."+strings.ToUpper(uuid.NewString()[:8])+"@k24.example.test")
	if err != nil {
		t.Fatal(err)
	}
	err = d.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := store.New(tx).SetEmployeeEmail(ctx, store.SetEmployeeEmailParams{TenantID: tenantID, ID: colleague, Email: &address})
		return e
	})
	if code, name := m11Constraint(err); code != "23505" || name != "employees_tenant_email_key" {
		t.Errorf("SetEmployeeEmail onto the live re-hire's address answered %q on %q (%v), want the named 23505", code, name, err)
	}
}

// ------------------------------------------------------------- K-14, K-24 --

// TestEmployeeHomeVenue_OptionalOnlyWithAnExternalRef is K-14: location_id may be NULL only
// for a row that carries an external_ref (employees_home_or_external_ref); a non-NULL one is
// still bound to a venue of the same tenant (the composite FK). And K-24's ref half: one LIVE
// row per ref in a tenant; a deactivated row keeps its ref and the re-hire opens a new row
// under it; another tenant may hold the same ref; the ref has the URL-safe shape.
func TestEmployeeHomeVenue_OptionalOnlyWithAnExternalRef(t *testing.T) {
	d := appDB(t)
	tenantID, venue := m11Tenant(t, d)
	otherTenant, otherVenue := m11Tenant(t, d)
	ref := "EMP-" + strings.ToUpper(uuid.NewString()[:8])
	insert := func(tenant uuid.UUID, location *uuid.UUID, externalRef *string, status string) (uuid.UUID, error) {
		id := uuid.New()
		return id, m11Exec(t, d, tenant, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, external_ref)
		                                  VALUES ($1, $2, $3, 'k14 person', $4, $5)`, id, tenant, location, status, externalRef)
	}
	_, err := insert(tenantID, nil, nil, "invited")
	if code, name := m11Constraint(err); code != "23514" || name != "employees_home_or_external_ref" {
		t.Errorf("no venue and no ref answered %q on %q (%v), want 23514 on employees_home_or_external_ref", code, name, err)
	}
	first, err := insert(tenantID, nil, &ref, "active")
	if err != nil {
		t.Fatalf("a ref-anchored row without a venue: %v", err)
	}
	_, err = insert(tenantID, &venue, &ref, "invited")
	if code, name := m11Constraint(err); code != "23505" || name != "employees_tenant_external_ref_key" {
		t.Errorf("a second live row with the ref answered %q on %q (%v), want 23505 on employees_tenant_external_ref_key", code, name, err)
	}
	if _, err := insert(otherTenant, &otherVenue, &ref, "active"); err != nil {
		t.Errorf("another tenant cannot hold the same ref: %v", err)
	}
	_, err = insert(tenantID, &otherVenue, nil, "invited")
	if code, _ := m11Constraint(err); code != "23503" {
		t.Errorf("a venue of another tenant answered %q (%v), want the composite FK's 23503", code, err)
	}
	if err := m11Exec(t, d, tenantID, `UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE tenant_id = $1 AND id = $2`, tenantID, first); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if _, err := insert(tenantID, nil, &ref, "invited"); err != nil {
		t.Errorf("a re-hire under the deactivated row's ref was refused: %v", err)
	}
	for _, bad := range []string{"", ".hidden", "..", "a/b", "a b", "ä1", strings.Repeat("x", 65)} {
		b := bad
		_, err := insert(tenantID, &venue, &b, "invited")
		if code, name := m11Constraint(err); code != "23514" || name != "employees_external_ref_shape" {
			t.Errorf("the ref %q answered %q on %q, want 23514 on employees_external_ref_shape", bad, code, name)
		}
	}
	ok := strings.Repeat("x", 64)
	if _, err := insert(tenantID, &venue, &ok, "invited"); err != nil {
		t.Errorf("CONTROL: a 64-character ref was refused: %v", err)
	}
	// Locations: unique in the tenant (no live/deactivated split -- a venue is never
	// deactivated, K-20's active is a label), the same shape.
	vref := "LOC-" + strings.ToUpper(uuid.NewString()[:8])
	if err := m11Exec(t, d, tenantID, `UPDATE locations SET external_ref = $3 WHERE tenant_id = $1 AND id = $2`, tenantID, venue, vref); err != nil {
		t.Fatalf("bind the venue: %v", err)
	}
	err = m11Exec(t, d, tenantID, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'second', $2)`, tenantID, vref)
	if code, name := m11Constraint(err); code != "23505" || name != "locations_tenant_external_ref_key" {
		t.Errorf("a second venue with the ref answered %q on %q, want 23505 on locations_tenant_external_ref_key", code, name)
	}
	if err := m11Exec(t, d, otherTenant, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'theirs', $2)`, otherTenant, vref); err != nil {
		t.Errorf("another tenant cannot hold the same venue ref: %v", err)
	}
}

// ------------------------------------------------------------------- K-21 --

// TestEmployeeUpdatedAt_OnlyDirectoryColumnsOnEveryUpdatePath is K-21: updated_at belongs to
// migration 00037's trigger. It moves on INSERT and on every UPDATE path that changes a column
// the integration directory shows -- DeactivateEmployee, a FIRST ConsumeInviteAndActivate,
// SetEmployeeExternalRef, a rename (full_name, first_name, last_name), a new employee_code --
// and on NO other: MoveEmployee, SetEmployeeEmail, SetEmployeeDayCutoff (M15-02), a SECOND
// ConsumeInviteAndActivate (the status stays 'active'), a role change. A writer that names updated_at itself is overruled,
// on INSERT and on UPDATE.
func TestEmployeeUpdatedAt_OnlyDirectoryColumnsOnEveryUpdatePath(t *testing.T) {
	d := appDB(t)
	tenantID, venue := m11Tenant(t, d)
	var otherVenue uuid.UUID
	if err := d.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm11 second') RETURNING id`, tenantID).Scan(&otherVenue)
	}); err != nil {
		t.Fatal(err)
	}
	employee := uuid.New()
	before := time.Now().Add(-time.Hour)
	if err := m11Exec(t, d, tenantID, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, updated_at)
	                                    VALUES ($1, $2, $3, 'k21 person', 'invited', '2000-01-01T00:00:00Z')`, employee, tenantID, venue); err != nil {
		t.Fatal(err)
	}
	stamp := func() time.Time {
		t.Helper()
		var at time.Time
		if err := d.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT updated_at FROM employees WHERE tenant_id = $1 AND id = $2`, tenantID, employee).Scan(&at)
		}); err != nil {
			t.Fatal(err)
		}
		return at
	}
	last := stamp()
	if last.Before(before) {
		t.Fatalf("an INSERT naming updated_at = 2000-01-01 stored %v; the trigger must overrule it with the wall clock", last)
	}
	q := func(fn func(ctx context.Context, q *store.Queries) error) func() error {
		return func() error {
			return d.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
				return fn(ctx, store.New(tx))
			})
		}
	}
	consume := func() error {
		code, binding := randCodeHash(t), randCodeHash(t)
		if err := m11Exec(t, d, tenantID, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, consented_at, consent_binding_hash)
		                                    VALUES ($1, $2, $3, now() + interval '1 hour', now(), $4)`, tenantID, employee, code, binding); err != nil {
			return err
		}
		return q(func(ctx context.Context, s *store.Queries) error {
			_, err := s.ConsumeInviteAndActivate(ctx, store.ConsumeInviteAndActivateParams{TenantID: tenantID, CodeHash: code, ConsentBindingHash: binding})
			return err
		})()
	}
	ref := "K21-" + strings.ToUpper(uuid.NewString()[:8])
	email := "k21." + uuid.NewString()[:8] + "@k21.example.test"
	steps := []struct {
		name  string
		run   func() error
		moves bool
	}{
		{"ConsumeInviteAndActivate, first (invited -> active)", consume, true},
		{"ConsumeInviteAndActivate, second device (active stays active)", consume, false},
		{"MoveEmployee", q(func(ctx context.Context, s *store.Queries) error {
			_, err := s.MoveEmployee(ctx, store.MoveEmployeeParams{TenantID: tenantID, ID: employee, LocationID: otherVenue})
			return err
		}), false},
		{"SetEmployeeEmail", q(func(ctx context.Context, s *store.Queries) error {
			_, err := s.SetEmployeeEmail(ctx, store.SetEmployeeEmailParams{TenantID: tenantID, ID: employee, Email: &email})
			return err
		}), false},
		{"SetEmployeeExternalRef", q(func(ctx context.Context, s *store.Queries) error {
			_, err := s.SetEmployeeExternalRef(ctx, store.SetEmployeeExternalRefParams{TenantID: tenantID, ID: employee, ExternalRef: &ref})
			return err
		}), true},
		{"a role change", func() error {
			return m11Exec(t, d, tenantID, `UPDATE employees SET role = 'chef' WHERE tenant_id = $1 AND id = $2`, tenantID, employee)
		}, false},
		{"updated_at written by hand", func() error {
			return m11Exec(t, d, tenantID, `UPDATE employees SET updated_at = '2000-01-01T00:00:00Z' WHERE tenant_id = $1 AND id = $2`, tenantID, employee)
		}, false},
		{"a rename (full_name)", func() error {
			return m11Exec(t, d, tenantID, `UPDATE employees SET full_name = 'k21 renamed' WHERE tenant_id = $1 AND id = $2`, tenantID, employee)
		}, true},
		{"first_name", func() error {
			return m11Exec(t, d, tenantID, `UPDATE employees SET first_name = 'Maria' WHERE tenant_id = $1 AND id = $2`, tenantID, employee)
		}, true},
		{"last_name", func() error {
			return m11Exec(t, d, tenantID, `UPDATE employees SET last_name = 'Borg' WHERE tenant_id = $1 AND id = $2`, tenantID, employee)
		}, true},
		{"employee_code", func() error {
			return m11Exec(t, d, tenantID, `UPDATE employees SET employee_code = '1001' WHERE tenant_id = $1 AND id = $2`, tenantID, employee)
		}, true},
		{"the same employee_code again (no change)", func() error {
			return m11Exec(t, d, tenantID, `UPDATE employees SET employee_code = '1001' WHERE tenant_id = $1 AND id = $2`, tenantID, employee)
		}, false},
		// M11 API-6: the API's name write. It names directory columns only, so it moves the clock
		// when a value changes and not when the same values are written again.
		{"UpdateEmployeeNamesFromAPI", q(func(ctx context.Context, s *store.Queries) error {
			first, last, code := "Mary", "Borg", "1002"
			_, err := s.UpdateEmployeeNamesFromAPI(ctx, store.UpdateEmployeeNamesFromAPIParams{
				FirstName: &first, LastName: &last, FullName: "Mary Borg", EmployeeCode: &code, TenantID: tenantID, ID: employee})
			return err
		}), true},
		{"UpdateEmployeeNamesFromAPI, the same values again", q(func(ctx context.Context, s *store.Queries) error {
			first, last, code := "Mary", "Borg", "1002"
			_, err := s.UpdateEmployeeNamesFromAPI(ctx, store.UpdateEmployeeNamesFromAPIParams{
				FirstName: &first, LastName: &last, FullName: "Mary Borg", EmployeeCode: &code, TenantID: tenantID, ID: employee})
			return err
		}), false},
		// M15-02 (00064): the person's business-day cutoff is a setting, not a directory column.
		{"SetEmployeeDayCutoff", q(func(ctx context.Context, s *store.Queries) error {
			_, err := s.SetEmployeeDayCutoff(ctx, store.SetEmployeeDayCutoffParams{
				DayCutoff: pgtype.Time{Microseconds: int64(14 * time.Hour / time.Microsecond), Valid: true}, TenantID: tenantID, ID: employee})
			return err
		}), false},
		{"DeactivateEmployee", q(func(ctx context.Context, s *store.Queries) error {
			_, err := s.DeactivateEmployee(ctx, store.DeactivateEmployeeParams{TenantID: tenantID, ID: employee})
			return err
		}), true},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		now := stamp()
		switch {
		case s.moves && !now.After(last):
			t.Errorf("%s: updated_at stayed %v; a directory column changed", s.name, last)
		case !s.moves && !now.Equal(last):
			t.Errorf("%s: updated_at moved %v -> %v; no directory column changed", s.name, last, now)
		}
		last = now
	}
}

// ---------------------------------------------------------- K-14 readers --

// employeeLocationReaders is every db/queries statement that reads or returns
// employees.location_id, counted when K-14 made the column nullable (M11 API-1) and reviewed
// one by one (the API-1 report lists each with what a NULL means for it):
//
//	GetEmployeeActivationContext  the activation's Wi-Fi venue -> none (internal/invite)
//	GetEmployeeForTap             the home venue of the cross-location fact -> not cross-location;
//	                              (M15-02) the branch level of the business-day cutoff -> skipped,
//	                              coalesce(person, department, business)
//	ListPanelEmployees            roster venue name and the venue filter -> "No home venue"
//	GetPanelEmployeeForAction     the action card's placement -> "No home venue"; Move gives one
//	MoveEmployee                  writes a venue (never NULL) and returns it
//	CreateEmployee                the panel always places somebody (never NULL)
//	ConsumeInviteAndActivate      returned to the activation -> none
//	InsertManualTransaction       the record's venue -> the manager's choice (K-14)
//	CountLocationReferences       a venue's references -> a NULL never counts
//	LockEmployeeForExternalRefChange  (new in API-1) no home venue -> the ref cannot be removed
//	CountPanelEmployeesByStatus   (M12-17) the chips' venue filter -> counted in `everyone`, and
//	                              in `matching` unless a venue is picked: where the list shows them
//	ListRollEmployees             (M12-21) the Roll's home venue -> no other-venue mark; the
//	                              person's counted shifts are Totals.OtherVenueUnknown
//	ListDayCutoffPeople           (M15-07) the branch level of the business-day settings -> the
//	                              person inherits no branch (GetEmployeeForTap's skipped level),
//	                              a branch filter does not match them, their shift is the
//	                              department's or none
var employeeLocationReaders = []string{
	"ConsumeInviteAndActivate", "CountLocationReferences", "CountPanelEmployeesByStatus", "CreateEmployee", "GetEmployeeActivationContext",
	"GetEmployeeForTap", "GetPanelEmployeeForAction", "InsertManualTransaction", "ListDayCutoffPeople", "ListPanelEmployees",
	"ListRollEmployees", "LockEmployeeForExternalRefChange", "MoveEmployee",
	// M16-23: the panel's approval list names the home venue, NULL for none (LEFT JOIN). M16-45: the
	// usual shift reads the home venue's shift and name, NULL for none (LEFT JOIN; a department's
	// shift can still apply).
	"ListOpenActivationRequests", "GetEmployeeUsualShift",
	// M17-08: the dated home unit's writer copies the employee's home venue (and department) into the row
	// in the transaction that placed them; an employee with no home venue gets NO row -- the statement
	// carries e.location_id IS NOT NULL and returns zero rows: unit-less (K-14), never a guessed venue.
	"InsertEmployeeUnitAssignment",
	// M17-04 (ADR 0052 Ç1): the scope of a branch manager's read. A punch is the view's when its venue AND the
	// person's home venue are in it (EXISTS over employees.location_id); a person list is the view's when the home
	// venue is. An employee with no home venue is in NO branch's view -- head office's alone (scope_all) -- never a
	// guess (K-14).
	"CountPanelTransactionsByVerdict", "ListFlaggedForReview", "ListCheckoutsWithoutCheckIn", "ListOpenCheckIns",
	"ListPanelTransactions", "ListTapsTakenTogether", "ListWorkedShiftEvents", "CountAnomalySignals", "CountMaskedOpenCheckIns",
	"CountOnTheFloorByVenue", "CountPendingFlagged", "CountPendingPunchClaims", "CountPracticeTaps", "CountReviewsSince",
	"GetRosterCursorAnchor", "ListAnomalyPeople", "ListAnomalyPolicySids", "ListAnomalyVenues", "ListPendingPunchClaims",
	"ListRecentDeletionRequests", "ListRecentTapsForEmployee", "TenantHasAnyTransaction",
	// M17-04 audit (LOW, D2): the roster's last-taps strip and the review's decision banner carry the same punch rule.
	"ListLastTapsForEmployees", "GetTransactionReviewInView",
	// M17-32: the parity path's countable set carries ListWorkedShiftEvents' scope predicate (EXISTS over
	// employees.location_id): a person with no home venue is head office's alone, never a branch's. The parity
	// cutoff read is no longer a query of its own (M17-34 B2: ledger.ParityCutoffs reads M17-28's dated rows).
	"ListCountablePunches",
	// Audit rounds 2 (item 9), 6, 7 and 8: a branch view's plaque "last seen" and chip reads -- the punch rule. Head
	// office's ListTagLastSeen reads every tap, as before M17-04.
	"ListTagViewCounters",
	// Audit rounds 5 and 6: Odd shapes' plaque rows -- head office's two (the punch rule a belt) and a branch view's
	// own counters (ListAnomalyPlaquesInView) -- read the punch rule.
	"ListAnomalyPlaques", "ListAnomalyPlaqueJumps", "ListAnomalyPlaquesInView",
	// M17-04: an approval's in-write scope check reads the requester's home venue (no home venue: in no scope).
	"LockActivationRequestForDecision",
	// M17-06: the person card and the People directory's counts are the view's when the home venue is (the list's
	// rule); an employee with no home venue is in no branch's view and in no unit count (units count only a home
	// venue that is set) -- head office's card names no venue for them.
	"GetEmployeeCardInView", "CountDirectory", "CountUpcomingBirthdays",
	// M17-06 round 2: the card's activity is read only while the person's home venue is in the view (an EXISTS over
	// employees.location_id); no home venue -- in no branch's view, head office's alone.
	"ListEmployeeCardActivity",
	// M17-14 round 2: the plan write's person lock returns the profile venue for the person scope question
	// (tenant.PersonInScopeTx's rule); a person with no home venue is in no branch's scope -- head office alone is told
	// why they cannot be planned (K-14), a branch manager gets the one dateless answer.
	"LockPlanPerson",
	// M17-16: the Shifts grid's people return the profile venue for ONE question -- does the person card's own
	// route open for the request's view (its scope reads that venue, M17-04)? A person with no home venue gets no
	// card link (in no branch's view); their row is drawn all the same, because the grid's rows are the dated unit's
	// (M17-08), never the profile venue's.
	"ListShiftGridPeople",
	// M17-22: the leave write's person lock returns the profile venue for ONE question -- may the actor read the
	// person (ActEmployeeRead, M17-14's rule)? It decides only whether a refusal names the archive or the date; the
	// record's own view is the dated unit's (M17-20's definition), never the profile venue's. A person with no home
	// venue is readable by head office alone (K-14).
	"LockLeavePerson",
	// M17-56: the employee's own request locks the person's row as LockLeavePerson does (FOR SHARE, the 'leave:' key)
	// and returns the same columns into the same type; the profile venue answers no question there -- the requester is
	// the session's person, with no view to ask -- so a person with no home venue asks exactly as one with one (K-14).
	"LockLeaveRequester",
	// M17-25: the card's annual leave section returns the profile venue for ONE question -- may the actor read the
	// person's leave at all (ActLeaveRead over the card's own venue, M17-06's card)? No: the one ErrUnknownPerson. The
	// records' own view is the dated unit's (M17-20's definition). A person with no home venue is readable by head
	// office alone (K-14), a branch manager gets the one answer.
	"GetLeaveCardPerson",
	// M17-40: the Overtime page's row people return the profile venue for ONE question -- does the person card's own
	// route open for the view (tenant.CardOpensIn, GetEmployeeCardInView's predicate)? A name links the card only then;
	// the row itself is the view's by the dated unit on the month's last day (M17-08), never by the profile venue. A
	// person with no home venue gets a link from head office alone (K-14).
	"ListOvertimeRowPeople",
	// M17-43: /v1's employment sub-resource. The read names the home venue and its ref, NULL for none (LEFT JOIN): the
	// answer's locationRef is null, never a guessed venue (K-14). The move writes a venue (never NULL -- the ref was
	// resolved first) and returns it, as MoveEmployee. The unit row copies the home venue as InsertEmployeeUnitAssignment
	// does, e.location_id IS NOT NULL in its WHERE: a person with no home venue gets no row.
	"GetEmployeeEmploymentAPI", "SetEmployeeLocationFromAPI", "InsertEmployeeUnitAssignmentAPI",
	// M17-47q: the queues' "Week locked" badge carries the queues' own punch rule (EXISTS over employees.location_id): a
	// person with no home venue is head office's alone. The unit the badge reads is the dated one (M17-08), never the
	// profile venue.
	"ListLockedRecordsOfPage",
	// Q13 S6: the anonymisation's write reads the home venue for one thing -- an employee with no home venue keeps a
	// placeholder integration reference ('deleted-<id>'), because 00037's employees_home_or_external_ref needs one of
	// the two; a person with a home venue has the reference cleared. No venue is guessed or written (K-14).
	"AnonymiseEmployee",
	// Q13-S5: the business eraser's write and its readback read the home venue for the same one thing as AnonymiseEmployee
	// -- 00037's employees_home_or_external_ref: a person with no home venue keeps the placeholder 'deleted-<id>', a
	// person with one has the reference cleared, and the readback counts a row whose reference is not that. No venue is
	// guessed or written (K-14).
	"EraseEmployeeIdentifiers", "ReadErasureLeftovers",
}

// employeeLocationNonReaders are the statements the wide net below catches -- they name employees
// and a location_id or a wildcard -- that do NOT read employees.location_id, each with what its
// location_id is. A statement is in exactly one of the two lists.
var employeeLocationNonReaders = map[string]string{
	"ListTimesheetShiftEvents":         "t.location_id, the record's venue; employees is joined for full_name (M11 API-14: ListWorkedShiftEvents' columns)",
	"ListWorkedShiftEventsForEmployee": "t.location_id, the record's venue; employees is joined for full_name (M16-31: ListWorkedShiftEvents' columns)",
	// M11 API-1c: the manager's record at a holding peer's venue -- location_id is WRITTEN NULL (K-30:
	// a site row names no local venue) and the venue is the peer's site_location_id; employees is
	// read for the id and the department alone, so an employee with no home venue is filed the same.
	"InsertManualSiteTransaction": "writes location_id NULL and the peer's site_location_id; employees is read for id and department_id",
	// M15-16: the manual record answering a punch claim -- its venue is the ANCHOR's a.location_id (a
	// transactions row), never the employee's; employees is read for id and department_id, so a
	// person with no home venue is filed the same (at the anchor's venue).
	"InsertManualTransactionAtAnchor": "a.location_id, the claim's anchor's venue; employees is read for id and department_id",
	// M17-30: the day modal's manual record -- its venue is the PARAMETER, resolved as l.id inside the tenant and
	// active, never the employee's; employees is read for id and department_id, so a person with no home venue is
	// filed the same (at the chosen venue).
	"InsertManualTransactionAtVenue": "l.id, the chosen venue (tenant and active); employees is read for id and department_id",
	// M17-53: the manual records' period read for /v1.
	"ListManualRecordsPage": "t.location_id, the record's venue (and its site ids); employees is joined for external_ref and employee_code",
	// M17-16: the shift log's children -- c.location_id is the log entry's venue (shift_log's own column, the scope
	// predicate's subject); employees is joined for full_name alone.
	"ListShiftLogChildren": "c.location_id, the shift log entry's venue; employees is joined for full_name",
	// M17-44: the shift plan's period read for /v1 -- s.location_id is the planned slice's venue (planned_shifts' own
	// column, and the optional venue filter's subject), never the person's home venue; employees is joined for external_ref and employee_code, so a person
	// with no home venue (K-14) is listed like any other.
	"ListAPIShiftsPage": "s.location_id, the planned slice's venue (and the optional filter's subject); employees is joined for external_ref and employee_code",
	// M17-44b: the plan write's answer and its replay -- ListAPIShiftsPage's columns over one API entry's 'created'
	// children; s.location_id is the slice's venue, never the person's home venue, so a person with no home venue (K-14)
	// is answered like any other.
	"ListAPIShiftsOfEntry": "s.location_id, the written slice's venue; employees is joined for external_ref and employee_code",
}

// TestEmployeeLocationReaders_Counted pins K-14's count: the statements of db/queries that
// touch employees.location_id are exactly employeeLocationReaders. A new reader is red until
// somebody decides what it does with an employee who has no home venue and adds it to the list.
// (The Go readers are pinned by the type system: sqlc hands every one of them a *uuid.UUID.)
//
// THE NET IS WIDE AND THE NARROWING IS WRITTEN DOWN. Its first version recognised a reader by
// its shape -- alias.location_id, or a bare location_id in a statement naming no other table
// with that column -- and two shapes walked past it: a bare location_id beside a JOIN to
// locations (which has no such column, so it IS employees'), and a read through a wildcard
// (SELECT * in a CTE, alias.*, RETURNING *, sqlc.embed). So every statement that names employees
// and a location_id or a wildcard is a candidate, and each candidate is classified by hand:
// employeeLocationReaders or employeeLocationNonReaders. The shape reading stays as a check on
// the second list only -- a statement it calls a reader cannot be filed as a non-reader.
func TestEmployeeLocationReaders_Counted(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("read db/queries: %v", err)
	}
	nameRE := regexp.MustCompile(`(?m)^-- name: (\w+)`)
	employeesRE := regexp.MustCompile(`(?i)\bemployees\b`)
	locationRE := regexp.MustCompile(`(?i)\blocation_id\b`)
	wildcardRE := regexp.MustCompile(`(?i)\bSELECT\s+(?:DISTINCT\s+)?\*|\w\.\*|\bRETURNING\s+\*|\bsqlc\.embed\s*\(`)
	candidates := map[string]string{} // name -> statement
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		idx := nameRE.FindAllStringSubmatchIndex(src, -1)
		for i, m := range idx {
			end := len(src)
			if i+1 < len(idx) {
				end = idx[i+1][0]
			}
			var body strings.Builder
			for _, line := range strings.Split(src[m[1]:end], "\n") {
				if !strings.HasPrefix(strings.TrimSpace(line), "--") {
					body.WriteString(line + "\n")
				}
			}
			stmt := body.String()
			if employeesRE.MatchString(stmt) && (locationRE.MatchString(stmt) || wildcardRE.MatchString(stmt)) {
				candidates[src[m[2]:m[3]]] = stmt
			}
		}
	}

	readers := map[string]bool{}
	for _, name := range employeeLocationReaders {
		readers[name] = true
	}
	var unclassified []string
	for name, stmt := range candidates {
		_, non := employeeLocationNonReaders[name]
		switch {
		case readers[name] && non:
			t.Errorf("%s is in employeeLocationReaders AND employeeLocationNonReaders", name)
		case !readers[name] && !non:
			unclassified = append(unclassified, name)
		case non && employeeLocationShapeReads(stmt):
			t.Errorf("%s is filed as a non-reader, but it reads employees.location_id by alias or bare name", name)
		}
	}
	sort.Strings(unclassified)
	if len(unclassified) > 0 {
		t.Errorf("statements naming employees and a location_id or a wildcard, in neither list: %v -- decide what each "+
			"does with an employee who has no home venue (K-14) and add it to employeeLocationReaders, or say what it "+
			"reads instead in employeeLocationNonReaders", unclassified)
	}
	for name := range readers {
		if _, ok := candidates[name]; !ok {
			t.Errorf("employeeLocationReaders names %s, which the net no longer catches", name)
		}
	}
	for name := range employeeLocationNonReaders {
		if _, ok := candidates[name]; !ok {
			t.Errorf("employeeLocationNonReaders names %s, which the net no longer catches", name)
		}
	}
}

// employeeLocationShapeReads is the first version's reading: alias.location_id for an alias of
// employees, a bare location_id in a statement over employees that names no other table carrying
// the column, or location_id in an INSERT INTO employees column list.
func employeeLocationShapeReads(stmt string) bool {
	aliasRE := regexp.MustCompile(`(?i)\b(?:FROM|JOIN|UPDATE)\s+(?:public\.)?employees(?:\s+(?:AS\s+)?(\w+))?`)
	keywords := map[string]bool{"where": true, "set": true, "on": true, "left": true, "join": true, "inner": true, "order": true, "group": true}
	for _, am := range aliasRE.FindAllStringSubmatch(stmt, -1) {
		alias := strings.ToLower(am[1])
		if alias == "" || keywords[alias] {
			if regexp.MustCompile(`(?i)(^|[^.\w])location_id\b`).MatchString(stmt) &&
				!regexp.MustCompile(`(?i)\b(FROM|JOIN|UPDATE|INTO)\s+(public\.)?(locations|departments|tags|transactions)\b`).MatchString(stmt) {
				return true
			}
			continue
		}
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(alias) + `\.location_id\b`).MatchString(stmt) {
			return true
		}
	}
	return regexp.MustCompile(`(?i)\bINSERT\s+INTO\s+employees\s*\([^)]*\blocation_id\b`).MatchString(stmt)
}

// ------------------------------------------------------------------- RLS --

// TestRLS_InviteRequests_AnotherTenantsQueueIsInvisible is CLAUDE.md §8's mandatory RLS test
// for the K-17 queue: B's context reads none of A's requests through a probe WITHOUT a tenant
// predicate (a WHERE could explain a zero; only RLS can explain this one), cannot forge one
// stamped with A's tenant, and cannot lease, re-count or delete A's. Each negative has its
// positive control in A's own context.
func TestRLS_InviteRequests_AnotherTenantsQueueIsInvisible(t *testing.T) {
	d := appDB(t)
	assertAppRole(t, d)
	a, aVenue := m11Tenant(t, d)
	b, _ := m11Tenant(t, d)
	aEmployee := uuid.New()
	if err := m11Exec(t, d, a, `INSERT INTO employees (id, tenant_id, location_id, full_name) VALUES ($1, $2, $3, 'queue person')`, aEmployee, a, aVenue); err != nil {
		t.Fatal(err)
	}
	if err := m11Exec(t, d, a, `INSERT INTO invite_requests (tenant_id, employee_id) VALUES ($1, $2)`, a, aEmployee); err != nil {
		t.Fatalf("A queues its own request: %v", err)
	}
	probe := `SELECT count(*) FROM invite_requests WHERE employee_id = $1`
	if n := rawCountCtx(t, d, a, probe, aEmployee); n != 1 {
		t.Fatalf("positive control: A's context sees %d of its own requests, want 1", n)
	}
	if n := rawCountCtx(t, d, b, probe, aEmployee); n != 0 {
		t.Errorf("RLS FAILED: B's context reads %d of A's requests", n)
	}
	// The whole table from a context that queued nothing: B sees none of anybody's.
	var all int
	if err := d.WithTenant(context.Background(), b, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM invite_requests`).Scan(&all)
	}); err != nil {
		t.Fatal(err)
	}
	if all != 0 {
		t.Errorf("B's context, which queued nothing, reads %d request(s)", all)
	}
	assertWriteBlocked(t, "invite_requests", blockRLS,
		m11Exec(t, d, b, `INSERT INTO invite_requests (tenant_id, employee_id) VALUES ($1, $2)`, a, aEmployee))
	for _, s := range []string{
		`UPDATE invite_requests SET lease_until = now() + interval '1 hour', attempts = attempts + 1 WHERE employee_id = $1`,
		`DELETE FROM invite_requests WHERE employee_id = $1`,
	} {
		if err := m11Exec(t, d, b, s, aEmployee); err != nil {
			t.Fatalf("%s from B: %v", s, err)
		}
	}
	var lease *time.Time
	var attempts int
	if err := d.WithTenant(context.Background(), a, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT lease_until, attempts FROM invite_requests WHERE employee_id = $1`, aEmployee).Scan(&lease, &attempts)
	}); err != nil {
		t.Fatalf("A's request after B's UPDATE and DELETE: %v (B deleted it?)", err)
	}
	if lease != nil || attempts != 0 {
		t.Errorf("B leased or counted A's request: lease %v, attempts %d", lease, attempts)
	}
	// The grants hold too: a request cannot be re-dated or moved, even in its own context.
	assertPermissionDenied(t, "A re-dating its own request",
		m11Exec(t, d, a, `UPDATE invite_requests SET requested_at = now() - interval '1 day' WHERE employee_id = $1`, aEmployee))
	assertPermissionDenied(t, "A queueing with a chosen place in the line",
		m11Exec(t, d, a, `INSERT INTO invite_requests (tenant_id, employee_id, requested_at) VALUES ($1, $2, now() - interval '1 day')`, a, uuid.New()))
}

// ------------------------------------------------------------ lock_timeout --

// TestM11Migrations00037And00038_OpenWithASecondsLockTimeout (the API-13 security review, 00054's
// rule in deploy/README.md): 00037 takes ACCESS EXCLUSIVE on employees and locations, 00038 on
// tenants -- in the Up and in the Down. Each section's FIRST statement is SET LOCAL lock_timeout
// = '1s', so behind a long reader (the 02:30 backup's dump) the file gives up with 55P03 instead of
// queueing every later read of the table behind its lock. A pin on the text, not a lock race: the
// behaviour of that first statement inside goose's transaction is measured by
// TestAuditLog00054_GivesUpAfterASecondBehindAnOpenWrite and
// TestEmployees00056_GivesUpAfterASecondBehindAnOpenWrite, and a race here would queue an ACCESS
// EXCLUSIVE on tenants -- which every other package's tests read -- for a second.
//
// MUTANTS: the SET LOCAL removed from any section, moved below its first ALTER or DO, or a longer
// timeout -> red.
func TestM11Migrations00037And00038_OpenWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	for _, file := range []string{
		"00037_add_external_refs_and_the_invite_queue.sql",
		"00038_add_api_access_to_tenants.sql",
	} {
		up, down := opMigrationSections(t, file)
		for name, section := range map[string]string{"Up": up, "Down": down} {
			var first string
			for _, line := range strings.Split(section, "\n")[1:] {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "--") {
					continue
				}
				first = line
				break
			}
			if first != want {
				t.Errorf("%s's %s opens with %q, want %q", file, name, first, want)
			}
		}
	}
}
