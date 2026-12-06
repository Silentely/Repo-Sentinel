CREATE TABLE module_capability_policies (
  id character varying PRIMARY KEY NOT NULL,
  account_id bigint NOT NULL,
  repository_id character varying NOT NULL DEFAULT '',
  module character varying NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  auto_enabled boolean NOT NULL DEFAULT true,
  manual_read_enabled boolean NOT NULL DEFAULT true,
  write_enabled boolean NOT NULL DEFAULT false,
  updated_by character varying NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX modulecapabilitypolicy_account_id_repository_id_module ON module_capability_policies (account_id, repository_id, module);
CREATE INDEX modulecapabilitypolicy_account_id_module ON module_capability_policies (account_id, module);
