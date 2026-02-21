//go:build ignore

package main

import (
	"database/sql"
	"fmt"

	_ "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

func main() {
	db, err := sql.Open("mysql", "root:@tcp(127.0.0.1:3306)/testdb")
	if err != nil {
		panic(err)
	}
	defer db.Close()

	password := "admin123"
	hash, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)

	_, err = db.Exec(`
		INSERT INTO users (username, password, email, phone, role) 
		VALUES (?, ?, 'admin@gym.com', '09000000000', 'admin')
	`, "admin", string(hash))

	if err != nil {
		fmt.Println("❌ Error:", err)
		return
	}

	fmt.Println("✅ Admin created!")
	fmt.Println("Username: admin")
	fmt.Println("Password: admin123")
}
