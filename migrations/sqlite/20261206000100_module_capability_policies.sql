CREATE TABLE module_capability_policies (
  id text PRIMARY KEY NOT NULL,
  account_id integer NOT NULL,
  repository_id text NOT NULL DEFAULT '',
  module text NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  auto_enabled boolean NOT NULL DEFAULT true,
  manual_read_enabled boolean NOT NULL DEFAULT true,
  write_enabled boolean NOT NULL DEFAULT false,
  updated_by text NOT NULL DEFAULT '',
  created_at datetime NOT NULL,
  updated_at datetime NOT NULL
);
CREATE UNIQUE INDEX modulecapabilitypolicy_account_id_repository_id_module ON module_capability_policies (account_id, repository_id, module);
CREATE INDEX modulecapabilitypolicy_account_id_module ON module_capability_policies (account_id, module);
