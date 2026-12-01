package usagehistory

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
)

type ScopeQuery struct {
	Query, SelectedClient string
	Limit, Offset         int
	Names                 map[string]string
}

type ClientOption struct {
	ClientID string `json:"client_id"`
	UserName string `json:"user_name"`
}

type TenantOption struct {
	ID          *string `json:"id"`
	Name        string  `json:"name"`
	Attribution string  `json:"attribution"`
}

type ClientScope struct {
	Rows            []ClientOption `json:"rows"`
	Total           int            `json:"total"`
	Limit           int            `json:"limit"`
	Offset          int            `json:"offset"`
	SelectedInScope *bool          `json:"selected_in_scope"`
	Selected        *ClientOption  `json:"selected"`
	TenantOptions   []TenantOption `json:"tenant_options"`
}

// ClientScope derives choices from historical facts, independently of the selected client.
func (s *Store) ClientScope(ctx context.Context, f Filter, q ScopeQuery) (ClientScope, error) {
	f.Client = ""
	if q.Limit <= 0 {
		q.Limit = 50
	}
	q.Limit = min(q.Limit, 100)
	q.Offset = max(q.Offset, 0)
	result := ClientScope{Rows: []ClientOption{}, Limit: q.Limit, Offset: q.Offset, TenantOptions: []TenantOption{}}
	tx, err := s.readDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer rollbackQuery(tx)
	query, args := f.facts()
	query += `SELECT client_id,MAX(printf('%020lld',at)||id) FROM filtered GROUP BY client_id ORDER BY client_id`
	options := []ClientOption{}
	latest := map[string]string{}
	err = eachRow(ctx, tx, query, args, func(rows *sql.Rows) error {
		var item ClientOption
		var key string
		if err := rows.Scan(&item.ClientID, &key); err != nil {
			return err
		}
		latest[item.ClientID] = key[20:]
		if name := q.Names[item.ClientID]; name != "" {
			item.UserName = name
		}
		if item.UserName == "" {
			item.UserName = item.ClientID
		}
		options = append(options, item)
		return nil
	})
	if err != nil {
		return result, err
	}
	stmt, err := tx.PrepareContext(ctx, "SELECT user_name FROM history_identity WHERE request_id=? AND client_id=?")
	if err != nil {
		return result, err
	}
	for i := range options {
		item := &options[i]
		if q.Names[item.ClientID] != "" {
			continue
		}
		var name string
		if err := stmt.QueryRowContext(ctx, latest[item.ClientID], item.ClientID).Scan(&name); err != nil && !errors.Is(err, sql.ErrNoRows) {
			if errClose := stmt.Close(); errClose != nil {
				return result, errors.Join(err, errClose)
			}
			return result, err
		}
		if name != "" {
			item.UserName = name
		}
	}
	if err := stmt.Close(); err != nil {
		return result, err
	}
	if q.SelectedClient != "" {
		selected := false
		result.SelectedInScope = &selected
		for _, item := range options {
			if item.ClientID == q.SelectedClient {
				selected = true
				copy := item
				result.Selected = &copy
				break
			}
		}
	}
	needle := strings.ToLower(strings.TrimSpace(q.Query))
	options = slices.DeleteFunc(options, func(item ClientOption) bool {
		return needle != "" && !strings.Contains(strings.ToLower(item.ClientID), needle) &&
			!strings.Contains(strings.ToLower(item.UserName), needle)
	})
	slices.SortFunc(options, func(a, b ClientOption) int {
		if cmp := strings.Compare(strings.ToLower(a.UserName), strings.ToLower(b.UserName)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ClientID, b.ClientID)
	})
	result.Total = len(options)
	from := min(q.Offset, len(options))
	to := min(from+q.Limit, len(options))
	result.Rows = append(result.Rows, options[from:to]...)

	// The tenant picker must retain all historical tenants in the wider scope.
	f.Tenant, f.Attribution = "", ""
	query, args = f.facts()
	query += `SELECT tenant_id,MAX(tenant_name),attribution FROM filtered GROUP BY tenant_id,attribution ORDER BY attribution,tenant_id`
	err = eachRow(ctx, tx, query, args, func(rows *sql.Rows) error {
		var item TenantOption
		if err := rows.Scan(&item.ID, &item.Name, &item.Attribution); err != nil {
			return err
		}
		result.TenantOptions = append(result.TenantOptions, item)
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
