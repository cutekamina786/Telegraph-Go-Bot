package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"time"

	"github.com/joho/godotenv"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

var ctx = context.Background()
var _ = godotenv.Load(".env")
var dsn = os.Getenv("DATABASE_URL")
var sqldb = sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn)))
var db = bun.NewDB(sqldb, pgdialect.New())

// Reset on new features [Not in Production]
// var _ = db.ResetModel(ctx, (*User)(nil))

// initDB creates the table (if needed) and tunes the connection pool.
// Called from main() so that failures are visible instead of silently ignored.
func initDB() error {
	// Free Postgres instances drop idle connections, so recycle them regularly.
	sqldb.SetMaxOpenConns(10)
	sqldb.SetMaxIdleConns(5)
	sqldb.SetConnMaxLifetime(10 * time.Minute)
	var err error
	for i := 1; i <= 5; i++ {
		_, err = db.NewCreateTable().Model((*User)(nil)).IfNotExists().Exec(ctx)
		if err == nil {
			return nil
		}
		fmt.Printf("Database init failed (attempt %v/5): %v\n", i, err)
		time.Sleep(time.Duration(i) * 2 * time.Second)
	}
	return err
}

func GetAllUsers() []User {
	users := make([]User, 0)
	err := db.NewSelect().
		Model(&users).
		ColumnExpr("id").
		Scan(context.Background())
	if err != nil {
		fmt.Printf("Error: '%v', while calling GetAllUsers\n", err)
	}
	return users
}

// AddUser registers a user. Already existing users are silently skipped
// (previously every single message caused a "duplicate key" error).
func AddUser(id int64) error {
	user := User{ID: id}
	_, err := db.NewInsert().
		Model(&user).
		On("CONFLICT (id) DO NOTHING").
		Exec(ctx)
	return err
}

func DeleteUser(id int64) error {
	user := User{ID: id}
	_, err := db.NewDelete().
		Model(&user).
		Where("id = ?", id).
		Exec(ctx)
	return err
}

// getUserChecked is like GetUser but tells the caller if the database failed.
// A user that doesn't exist yet is not an error (empty user is returned).
func getUserChecked(id int64) (*User, error) {
	var token string
	var tokens []string
	err := db.NewSelect().
		Model((*User)(nil)).
		Column("tokens", "account").
		Where("id = ?", id).
		Scan(ctx, pgdialect.Array(&tokens), &token)
	if err != nil && err != sql.ErrNoRows {
		return &User{ID: id}, err
	}
	return &User{ID: id, Account: token, Tokens: tokens}, nil
}

func GetUser(id int64) *User {
	u, err := getUserChecked(id)
	if err != nil {
		fmt.Printf("Error: '%v', while calling GetUser\n", err)
	}
	return u
}

func AddAccount(id int64, token string) error {
	user := GetUser(id)
	ts := append(user.Tokens, token)
	_, err := db.NewUpdate().
		Model((*User)(nil)).
		Set("tokens = ?", pgdialect.Array(ts)).
		Where("id = ?", id).
		Exec(ctx)
	if err != nil {
		fmt.Printf("Error: '%v', while calling AddAccount\n", err)
	}
	return err
}

func SetDefaultAccount(id int64, token string) error {
	_, err := db.NewUpdate().
		Model((*User)(nil)).
		Set("account = ?", token).
		Where("id = ?", id).
		Exec(ctx)
	if err != nil {
		fmt.Printf("Error: '%v', while calling SetDefaultAccount\n", err)
	}
	return err
}

// Index 0 is always the default account, the rest are the added accounts.
func GetAllAccounts(id int64) []string {
	user := GetUser(id)
	tokens := []string{user.Account}
	tokens = append(tokens, user.Tokens...)
	return tokens
}

func RemoveAccount(id int64, token string) error {
	user := GetUser(id)
	newTs := []string{}
	for _, t := range user.Tokens {
		if t != token {
			newTs = append(newTs, t)
		}
	}
	_, err := db.NewUpdate().
		Model((*User)(nil)).
		Set("tokens = ?", pgdialect.Array(newTs)).
		Where("id = ?", id).
		Exec(ctx)
	if err != nil {
		fmt.Printf("Error: '%v', while calling RemoveAccount\n", err)
	}
	return err
}

func UsersCount() int {
	n, err := db.NewSelect().Model((*User)(nil)).Count(ctx)
	if err != nil {
		fmt.Printf("Error: '%v', while calling UsersCount\n", err)
		return 0
	}
	return n
}

// ToDo: Rename Column ID (id) to UserID (user_id)
type User struct {
	bun.BaseModel `bun:"table:users,alias:u"`
	ID            int64    `bun:",pk"`
	Tokens        []string `bun:",array"`
	Account       string
}
