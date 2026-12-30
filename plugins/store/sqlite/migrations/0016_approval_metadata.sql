ALTER TABLE approvals ADD COLUMN authorized_roles_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE approvals ADD COLUMN member_bays_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE approvals ADD COLUMN self_approved INTEGER NOT NULL DEFAULT 0;
ALTER TABLE approvals ADD COLUMN approver_role TEXT NOT NULL DEFAULT '';
ALTER TABLE approvals ADD COLUMN auth_method TEXT NOT NULL DEFAULT '';
