package system

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"slices"
	"strings"
)

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

// Access is rebuilt from active bindings for each authenticated request.
type Access struct {
	Roles       []string
	Items       []MenuItem
	Permissions []string
	MenuIDs     []int64
}

func LoadAccess(ctx context.Context, db *gorm.DB, scope Scope, adminType string, adminID int64) (Access, error) {
	var rows []struct {
		Role       string
		MenuID     int64
		ParentID   *int64
		MenuKey    string
		Name       string
		Permission string
		RoutePath  string
		MenuType   string
		Sort       int
		Visible    bool
	}
	access := Access{Items: []MenuItem{}, Permissions: []string{}}
	if !scope.Valid() || adminID <= 0 {
		return access, ErrInput
	}
	err := db.WithContext(ctx).Raw(`SELECT r.code AS role,m.id AS menu_id,m.parent_id,m.menu_key,m.name,m.permission,m.route_path,m.menu_type,m.sort,m.visible
 FROM sys_admin_role a
 JOIN sys_role r ON r.id=a.role_id AND r.scope_type=a.scope_type AND r.scope_id=a.scope_id AND r.status='active'
 LEFT JOIN sys_role_menu rm ON rm.role_id=r.id
 LEFT JOIN sys_menu m ON m.id=rm.menu_id AND m.scope_type=r.scope_type AND m.scope_id=r.scope_id AND m.status='active'
 WHERE a.scope_type=? AND a.scope_id=? AND a.admin_type=? AND a.admin_id=?
 ORDER BY m.sort,m.id,r.id`, scope.Type, scope.ID, adminType, adminID).Scan(&rows).Error
	if err != nil {
		return access, err
	}
	if len(rows) == 0 {
		return access, ErrRoleMissing
	}
	seen := map[int64]bool{}
	var leaves []struct {
		ID, ParentID int64
		Item         MenuItem
	}
	for _, row := range rows {
		if !slices.Contains(access.Roles, row.Role) {
			access.Roles = append(access.Roles, row.Role)
		}
		if row.MenuID == 0 || seen[row.MenuID] {
			continue
		}
		seen[row.MenuID] = true
		if scope.Type == "tenant" && (row.MenuKey == "codegen" || row.Permission == "codegen") {
			continue
		}
		access.MenuIDs = append(access.MenuIDs, row.MenuID)
		if row.MenuType == "directory" {
			continue // directories group pages; they grant no permission
		}
		permission := row.Permission
		if permission == "" {
			permission = row.MenuKey
		}
		access.Permissions = append(access.Permissions, permission)
		if row.Visible && row.MenuType == "menu" {
			var parentID int64
			if row.ParentID != nil {
				parentID = *row.ParentID
			}
			leaves = append(leaves, struct {
				ID, ParentID int64
				Item         MenuItem
			}{row.MenuID, parentID, MenuItem{Key: row.MenuKey, Label: row.Name, Path: row.RoutePath, Sort: row.Sort}})
		}
	}
	// Group granted pages under their directory. The directory is shown
	// whenever it has a granted child, even if the role was not explicitly
	// granted the directory itself; empty groups never appear.
	var dirs []struct {
		ID      int64
		MenuKey string
		Name    string
		Sort    int
	}
	if err := db.WithContext(ctx).Table("sys_menu").
		Select("id,menu_key,name,sort").
		Where("scope_type=? AND scope_id=? AND menu_type='directory' AND visible=1 AND status='active'", scope.Type, scope.ID).
		Order("sort,id").Scan(&dirs).Error; err != nil {
		return access, err
	}
	dirIndex := map[int64]int{}
	for _, dir := range dirs {
		dirIndex[dir.ID] = len(access.Items)
		access.Items = append(access.Items, MenuItem{Key: dir.MenuKey, Label: dir.Name, Sort: dir.Sort, Directory: true})
	}
	for _, leaf := range leaves {
		if idx, ok := dirIndex[leaf.ParentID]; ok {
			access.Items[idx].Children = append(access.Items[idx].Children, leaf.Item)
		} else {
			access.Items = append(access.Items, leaf.Item)
		}
	}
	access.Items = slices.DeleteFunc(access.Items, func(item MenuItem) bool {
		return item.Directory && len(item.Children) == 0
	})
	slices.SortStableFunc(access.Items, func(a, b MenuItem) int { return a.Sort - b.Sort })
	for i := range access.Items {
		slices.SortStableFunc(access.Items[i].Children, func(a, b MenuItem) int { return a.Sort - b.Sort })
	}
	return access, nil
}

func BindAdminRole(ctx context.Context, db *gorm.DB, scope Scope, adminType string, adminID int64, code string) error {
	if !scope.Valid() || adminID <= 0 || code == "" {
		return ErrInput
	}
	var role struct{ ID int64 }
	if err := db.WithContext(ctx).Table("sys_role").Select("id").Where("scope_type=? AND scope_id=? AND code=? AND status='active'", scope.Type, scope.ID, code).Take(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRoleMissing
		}
		return err
	}
	return db.WithContext(ctx).Exec(`INSERT IGNORE INTO sys_admin_role (scope_type,scope_id,admin_type,admin_id,role_id) VALUES (?,?,?,?,?)`, scope.Type, scope.ID, adminType, adminID, role.ID).Error
}

func ListRoles(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[Role], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_role", scope)
	if search != "" {
		q = q.Where("code LIKE ? OR name LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	result, err := page[Role](q, "id,code,name,description,status", "id DESC", number)
	if err != nil {
		return result, err
	}
	for i := range result.Items {
		var keys []string
		if err := db.WithContext(ctx).Table("sys_menu m").Select("m.menu_key").
			Joins("JOIN sys_role_menu rm ON rm.menu_id=m.id").
			Where("rm.role_id=? AND m.scope_type=? AND m.scope_id=?", result.Items[i].ID, scope.Type, scope.ID).Order("m.sort,m.id").Scan(&keys).Error; err != nil {
			return result, err
		}
		result.Items[i].MenuKeys = keys
	}
	return result, nil
}

// A delegated account creator may assign roles within their own grants. A role
// editor can already grant any catalogue entry in this scope.
func assignableRoles(db *gorm.DB, scope Scope, access Access) *gorm.DB {
	q := db.Table("sys_role r").Where("r.scope_type=? AND r.scope_id=? AND r.status='active'", scope.Type, scope.ID)
	if !slices.Contains(access.Roles, "owner") {
		q = q.Where("r.code<>'owner'")
	}
	if !slices.Contains(access.Permissions, "roles-write") {
		forbidden := db.Session(&gorm.Session{NewDB: true}).Table("sys_role_menu rm").Select("1").Where("rm.role_id=r.id")
		if len(access.MenuIDs) > 0 {
			forbidden = forbidden.Where("rm.menu_id NOT IN ?", access.MenuIDs)
		}
		q = q.Where("NOT EXISTS (?)", forbidden)
	}
	return q
}

func RoleOptions(ctx context.Context, db *gorm.DB, scope Scope, access Access) ([]Role, error) {
	var rows []Role
	err := assignableRoles(db.WithContext(ctx), scope, access).Select("id,code,name,description,status").Order("id").Scan(&rows).Error
	return rows, err
}

func CheckAssignableRole(ctx context.Context, db *gorm.DB, scope Scope, access Access, code string) error {
	var role Role
	if err := scopeQuery(db.WithContext(ctx), "sys_role", scope).Clauses(clause.Locking{Strength: "SHARE"}).Where("code=? AND status='active'", code).Take(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRoleMissing
		}
		return err
	}
	var count int64
	if err := assignableRoles(db.WithContext(ctx), scope, access).Where("r.id=?", role.ID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrForbidden
	}
	return nil
}

func MenuOptions(ctx context.Context, db *gorm.DB, scope Scope) ([]Menu, error) {
	var rows []Menu
	err := scopeQuery(db.WithContext(ctx), "sys_menu", scope).Select(menuColumns).Order("sort,id").Scan(&rows).Error
	return rows, err
}

func SaveRole(ctx context.Context, db *gorm.DB, scope Scope, id int64, in RoleInput, access Access) error {
	if !scope.Valid() || !codePattern.MatchString(strings.TrimSpace(in.Code)) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 120 {
		return ErrInput
	}
	in.Code, in.Name, in.Description = strings.TrimSpace(in.Code), strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Code == "owner" && !slices.Contains(access.Roles, "owner") {
		return ErrForbidden
	}
	if slices.Contains(in.MenuKeys, "") {
		return ErrInput
	}
	in.Status = normalizeStatus(in.Status)
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if id == 0 {
			result := tx.Exec(`INSERT INTO sys_role (scope_type,scope_id,code,name,description,status) VALUES (?,?,?,?,?,?)`, scope.Type, scope.ID, in.Code, in.Name, in.Description, in.Status)
			if result.Error != nil {
				return result.Error
			}
			if err := tx.Table("sys_role").Select("id").Where("scope_type=? AND scope_id=? AND code=?", scope.Type, scope.ID, in.Code).Take(&id).Error; err != nil {
				return err
			}
		} else {
			var role Role
			if err := scopeQuery(tx, "sys_role", scope).Clauses(clause.Locking{Strength: "UPDATE"}).Select("id,code").Where("id=?", id).Take(&role).Error; err != nil {
				return err
			}
			if role.Code != in.Code {
				return ErrInput
			}
			if role.Code == "owner" && (in.Status != "active" || (in.MenuKeys != nil && (!slices.Contains(in.MenuKeys, "roles") || !slices.Contains(in.MenuKeys, "roles-write")))) {
				return ErrForbidden
			}
			if err := tx.Exec("UPDATE sys_role SET name=?,description=?,status=? WHERE id=?", in.Name, in.Description, in.Status, id).Error; err != nil {
				return err
			}
		}
		if in.MenuKeys == nil {
			return nil
		}
		if err := tx.Exec("DELETE FROM sys_role_menu WHERE role_id=?", id).Error; err != nil {
			return err
		}
		for _, key := range uniqueStrings(in.MenuKeys) {
			var menuID int64
			if err := tx.Table("sys_menu").Select("id").Where("scope_type=? AND scope_id=? AND menu_key=?", scope.Type, scope.ID, key).Scan(&menuID).Error; err != nil {
				return err
			}
			if menuID == 0 {
				return ErrInput
			}
			if err := tx.Exec("INSERT INTO sys_role_menu (role_id,menu_id) VALUES (?,?)", id, menuID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

const menuColumns = "id,parent_id,menu_key AS `key`,name,route_path,icon,permission,menu_type,sort,visible,status"

func ListMenus(ctx context.Context, db *gorm.DB, scope Scope, search string, number int) (Page[Menu], error) {
	q := scopeQuery(db.WithContext(ctx), "sys_menu", scope)
	if search != "" {
		q = q.Where("menu_key LIKE ? OR name LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	return page[Menu](q, menuColumns, "sort,id", number)
}

func SaveMenu(ctx context.Context, db *gorm.DB, scope Scope, id int64, in MenuInput) error {
	if !scope.Valid() || !codePattern.MatchString(strings.TrimSpace(in.Key)) || strings.TrimSpace(in.Name) == "" {
		return ErrInput
	}
	in.Key, in.Name = strings.TrimSpace(in.Key), strings.TrimSpace(in.Name)
	if in.MenuType == "" {
		in.MenuType = "menu"
	}
	if in.MenuType != "directory" && in.MenuType != "menu" && in.MenuType != "button" {
		return ErrInput
	}
	if in.Visible == nil {
		value := true
		in.Visible = &value
	}
	in.Status = normalizeStatus(in.Status)
	var parentID *int64
	if in.ParentID != "" {
		value, err := in.ParentID.Int64()
		if err != nil || value < 1 {
			return ErrInput
		}
		parentID = &value
	}
	if scope.Type == "tenant" && (in.Key == "codegen" || strings.TrimSpace(in.Permission) == "codegen") {
		return ErrInput
	}
	values := []any{parentID, in.Key, in.Name, strings.TrimSpace(in.RoutePath), strings.TrimSpace(in.Icon), strings.TrimSpace(in.Permission), in.MenuType, in.Sort, *in.Visible, in.Status}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if id != 0 {
			var current struct {
				ID  int64
				Key string
			}
			if err := scopeQuery(tx, "sys_menu", scope).Select("id,menu_key AS `key`").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", id).Take(&current).Error; err != nil {
				return err
			}
			if current.Key != in.Key {
				return ErrInput
			}
			if (in.Key == "roles" || in.Key == "roles-write") && (in.Status != "active" || in.Permission != in.Key) {
				return ErrForbidden
			}
		}
		seen := map[int64]bool{id: true}
		for parent := parentID; parent != nil; {
			if *parent <= 0 || seen[*parent] {
				return ErrInput
			}
			seen[*parent] = true
			var row struct {
				ParentID *int64
				MenuType string
			}
			err := scopeQuery(tx, "sys_menu", scope).Select("parent_id,menu_type").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", *parent).Take(&row).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || row.MenuType == "button" {
				return ErrInput
			}
			if err != nil {
				return err
			}
			parent = row.ParentID
		}
		if id == 0 {
			return tx.Exec(`INSERT INTO sys_menu (scope_type,scope_id,parent_id,menu_key,name,route_path,icon,permission,menu_type,sort,visible,status) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, append([]any{scope.Type, scope.ID}, values...)...).Error
		}
		return tx.Exec(`UPDATE sys_menu SET parent_id=?,menu_key=?,name=?,route_path=?,icon=?,permission=?,menu_type=?,sort=?,visible=?,status=? WHERE id=? AND scope_type=? AND scope_id=?`, append(values, id, scope.Type, scope.ID)...).Error
	})
}
