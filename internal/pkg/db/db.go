package db

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"
)

var (
	NotInit     = errors.New("db wasn't initialized")
	AlreadyInit = errors.New("db already initialized")
)

var dbObj *sql.DB

func Ping() error {
	return dbObj.Ping()
}

func Open() (err error) {
	if dbObj != nil {
		return AlreadyInit
	}
	dbObj, err = sql.Open("pgx", dsn())
	if err != nil {
		return
	}
	err = dbObj.Ping()
	return
}

// Of several comma-separated hosts the primary is used.
func dsn() string {
	quote := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	params := []string{"target_session_attrs=read-write", "connect_timeout=5"}
	for _, param := range [][2]string{{"host", host}, {"port", port}, {"user", username}, {"password", password}, {"dbname", dbName}} {
		if param[1] != "" {
			params = append(params, param[0]+"='"+quote.Replace(param[1])+"'")
		}
	}
	return strings.Join(params, " ")
}

// Queries are written with "?", Postgres takes $1, $2, ...
func rebind(query string) string {
	parts := strings.Split(query, "?")
	result := parts[0]
	for i, part := range parts[1:] {
		result += "$" + strconv.Itoa(i+1) + part
	}
	return result
}

func Close() error {
	return dbObj.Close()
}

func QueryRow(query string, args ...interface{}) (*sql.Row, error) {
	if dbObj == nil {
		return nil, NotInit
	}

	return dbObj.QueryRow(rebind(query), args...), nil
}

func Query(query string, args ...interface{}) (*sql.Rows, error) {
	if dbObj == nil {
		return nil, NotInit
	}

	return dbObj.Query(rebind(query), args...)
}

func Exec(query string, args ...interface{}) (sql.Result, error) {
	if dbObj == nil {
		var emptyResult sql.Result
		return emptyResult, NotInit
	}

	return dbObj.Exec(rebind(query), args...)
}

func isExists(dbName string, tableName string, where string, args ...interface{}) (id int64, err error) {
	row, err := findRowBy(dbName, tableName, "id", where, args...)
	if err != nil {
		return
	}
	err = row.Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return
	}
	return id, nil
}

func insert(dbName string, tableName string, cols string, values string, args ...interface{}) (int64, error) {
	row, err := QueryRow("INSERT INTO "+dbName+"."+tableName+" ("+cols+") VALUES ("+values+") RETURNING id", args...)
	if err != nil {
		return 0, err
	}

	var id int64
	err = row.Scan(&id)
	return id, err
}

func findRowBy(dbName string, tableName string, cols string, where string, args ...interface{}) (*sql.Row, error) {
	if where == "" {
		where = "TRUE"
	}
	return QueryRow("SELECT "+cols+" FROM "+dbName+"."+tableName+" WHERE "+where, args...)
}

// For future use
//
// func findRowsBy(dbName string, tableName string, cols string, where string, args ...interface{}) (*sql.Rows, error) {
// 	if dbObj == nil {
// 		return nil, NotInit
// 	}
//
// 	if where == "" {
// 		where = "TRUE"
// 	}
// 	return Query("SELECT "+cols+" FROM "+dbName+"."+tableName+" WHERE "+where, args...)
// }

func updateBy(dbName string, tableName string, set string, where string, args ...interface{}) (int64, error) {
	if dbObj == nil {
		return 0, NotInit
	}

	if where == "" {
		where = "TRUE"
	}
	result, err := Exec("UPDATE "+dbName+"."+tableName+" SET "+set+" WHERE "+where, args...)
	if err != nil {
		return 0, err
	}

	return result.RowsAffected()
}

func removeBy(dbName string, tableName string, where string, args ...interface{}) (int64, error) {
	if dbObj == nil {
		return 0, NotInit
	}

	if where == "" {
		where = "TRUE"
	}
	result, err := Exec("DELETE FROM "+dbName+"."+tableName+" WHERE "+where, args...)
	if err != nil {
		return 0, err
	}

	return result.RowsAffected()
}

func truncate(dbName string, tableName string) error {
	if dbObj == nil {
		return NotInit
	}

	_, err := Exec("TRUNCATE TABLE " + dbName + "." + tableName + " RESTART IDENTITY")
	if err != nil {
		return err
	}
	return nil
}
