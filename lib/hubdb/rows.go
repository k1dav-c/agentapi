package hubdb

import "database/sql"

// Each calls row with the scan of each row query returns.
func Each(db *sql.DB, query string, row func(scan func(...any) error) error) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			_ = rows.Close()
			return err
		}
	}
	return CloseRows(rows)
}

// CloseRows closes rows, with the error that ended them if any. lib/statedb
// uses it too.
func CloseRows(rows *sql.Rows) error {
	err := rows.Err()
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	return err
}
