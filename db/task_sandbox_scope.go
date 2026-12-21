package db

// TaskSandboxAlive reports whether a task row still exists and is neither
// deleted nor archived. The sandbox startup reconciliation uses it to decide
// whether a runner-side worker is an orphan.
func (d *DB) TaskSandboxAlive(taskID int64) (bool, error) {
	if d == nil || d.DB == nil || taskID <= 0 {
		return false, nil
	}
	var alive bool
	err := d.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL)`, taskID).Scan(&alive)
	return alive, err
}

// TaskCyberspaceAuthorizationScopes returns the creation-time confirmed
// authorization scope of a red-team task: root domains and IP/CIDR networks
// from task_redteam_authorization_scopes. It is read-only and used by the task
// sandbox to hand the same scope to the task's egress proxy (C1).
func (s *AssetStore) TaskCyberspaceAuthorizationScopes(taskID int64) (domains, cidrs []string, err error) {
	if s == nil || s.db == nil || taskID <= 0 {
		return nil, nil, nil
	}
	rows, err := s.db.Query(`SELECT kind, COALESCE(domain,''), COALESCE(net::text,'')
FROM task_redteam_authorization_scopes
WHERE task_id=$1 ORDER BY id`, taskID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, domain, netText string
		if err := rows.Scan(&kind, &domain, &netText); err != nil {
			return nil, nil, err
		}
		switch kind {
		case "root_domain":
			if domain != "" {
				domains = append(domains, domain)
			}
		case "ip", "cidr":
			if netText != "" {
				cidrs = append(cidrs, netText)
			}
		}
	}
	return domains, cidrs, rows.Err()
}
