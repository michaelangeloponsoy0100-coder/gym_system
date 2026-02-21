package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"strconv"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Global variable for Manila timezone
var loc *time.Location

// Initialize timezone - call this in your main() function
func initTimezone() {
	var err error
	loc, err = time.LoadLocation("Asia/Manila")
	if err != nil {
		log.Println("Failed to load Manila timezone, using UTC")
		loc = time.UTC
	}
}

// Helper function to get current Manila time
func now() time.Time {
	if loc == nil {
		initTimezone()
	}
	return time.Now().In(loc)
}

// Helper function to parse time and convert to Manila
func toManilaTime(t time.Time) time.Time {
	if loc == nil {
		initTimezone()
	}
	return t.In(loc)
}

/*
==========================================================================
                    AUTHENTICATION HANDLERS (UNIFIED)
==========================================================================
*/

// loginPage renders the unified login form for both admin and user
func loginPage(w http.ResponseWriter, r *http.Request) {
	message := r.URL.Query().Get("msg")
	data := struct{ Message string }{Message: message}

	if err := templates.ExecuteTemplate(w, "unified-login.html", data); err != nil {
		http.Error(w, "Template not found", 500)
		return
	}
}

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")

	var dbPassword, role string
	err := db.QueryRow("SELECT password, role FROM users WHERE username = ?", username).Scan(&dbPassword, &role)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(dbPassword), []byte(password)) != nil {
		http.Redirect(w, r, "/?msg=Invalid+credentials", http.StatusSeeOther)
		return
	}

	// Automatic redirect based on role
	if role == "admin" {
		http.Redirect(w, r, "/dashboard?user="+username+"&role=admin", http.StatusSeeOther)
	} else {
		http.Redirect(w, r, "/dashboard?user="+username+"&role=user", http.StatusSeeOther)
	}
}

// registerPage renders the account registration form
func registerPage(w http.ResponseWriter, r *http.Request) {
	message := r.URL.Query().Get("msg")
	data := struct{ Message string }{Message: message}

	if err := templates.ExecuteTemplate(w, "admin-register.html", data); err != nil {
		http.Error(w, "Template not found", 500)
		return
	}
}

func registerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/register", http.StatusSeeOther)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")
	email := r.FormValue("email")
	phone := r.FormValue("phone")

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Redirect(w, r, "/register?msg=Registration+failed", http.StatusSeeOther)
		return
	}

	_, err = db.Exec(`INSERT INTO users (username, password, email, phone, role) VALUES (?, ?, ?, ?, 'admin')`,
		username, hashedPassword, email, phone)
	if err != nil {
		http.Redirect(w, r, "/register?msg=Registration+failed", http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, "/?msg=Admin+registered+successfully", http.StatusSeeOther)
}

// dashboardPage routes to admin or user dashboard based on role
func dashboardPage(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("user")
	section := r.URL.Query().Get("section")

	if username == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	var role string
	err := db.QueryRow(
		"SELECT role FROM users WHERE username = ?",
		username,
	).Scan(&role)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	// ================= ADMIN =================
	if role == "admin" {

		// ---- ADMIN ATTENDANCE VIEW ----
		if section == "attendance" {

			type AttendanceRecord struct {
				User string
				Date string
				Time string
			}

			rows, err := db.Query(`
				SELECT username, checkin_time
				FROM attendance
				ORDER BY checkin_time DESC
			`)
			if err != nil {
				http.Error(w, "Failed to load attendance", 500)
				return
			}
			defer rows.Close()

			var records []AttendanceRecord
			for rows.Next() {
				var u string
				var ts time.Time
				rows.Scan(&u, &ts)

				manilaTime := toManilaTime(ts)
				records = append(records, AttendanceRecord{
					User: u,
					Date: manilaTime.Format("2006-01-02"),
					Time: manilaTime.Format("15:04:05"),
				})
			}

			data := struct {
				User       string
				Attendance []AttendanceRecord
			}{
				User:       username,
				Attendance: records,
			}

			templates.ExecuteTemplate(w, "admin-attendance.html", data)
			return
		}

		// ---- ADMIN DASHBOARD DEFAULT ----
		templates.ExecuteTemplate(w, "admin-dashboard.html", struct {
			User string
		}{User: username})
		return
	}

	// ================= USER =================
	if role == "user" {
		userDashboardPage(w, r)
		return
	}

	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

/*
==========================================================================
                        ADMIN HANDLERS
==========================================================================
*/

// membersPage handles adding/listing members - NOW WITH FACE REGISTRATION
func membersPage(w http.ResponseWriter, r *http.Request) {
	type Member struct {
		ID        int
		FirstName string
		LastName  string
		DOB       string
		Email     string
		Gender    string
		Country   string
		State     string
		City      string
		Address   string
		Pincode   string
		Phone     string
	}

	// ===== ADD MEMBER WITH FACE =====
	if r.Method == http.MethodPost {
		r.ParseForm()

		username := r.FormValue("email")
		rawPassword := r.FormValue("pincode")
		faceDescriptor := r.FormValue("face_descriptor")

		// Validate face descriptor
		if faceDescriptor == "" {
			http.Redirect(w, r, "/members?msg=Face+registration+required", http.StatusSeeOther)
			return
		}

		hashedPassword, _ := bcrypt.GenerateFromPassword([]byte(rawPassword), bcrypt.DefaultCost)

		// Start transaction
		tx, err := db.Begin()
		if err != nil {
			http.Error(w, "Database error", 500)
			return
		}
		defer tx.Rollback()

		// Insert user
		_, err = tx.Exec(`INSERT INTO users (username, password, email, phone, role) VALUES (?, ?, ?, ?, 'user')`,
			username, hashedPassword, r.FormValue("email"), r.FormValue("phone"))
		if err != nil {
			http.Redirect(w, r, "/members?msg=Failed+to+create+user", http.StatusSeeOther)
			return
		}

		// Insert member
		_, err = tx.Exec(`INSERT INTO members 
			(first_name, last_name, dob, email, gender, country, state, city, address, pincode, phone, username)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.FormValue("firstname"), r.FormValue("lastname"), r.FormValue("dob"),
			r.FormValue("email"), r.FormValue("gender"), r.FormValue("country"),
			r.FormValue("state"), r.FormValue("city"), r.FormValue("address"),
			r.FormValue("pincode"), r.FormValue("phone"), username)
		if err != nil {
			http.Redirect(w, r, "/members?msg=Failed+to+create+member", http.StatusSeeOther)
			return
		}

		// Insert face descriptor
		_, err = tx.Exec(`INSERT INTO face_data (username, descriptor) VALUES (?, ?)`,
			username, faceDescriptor)
		if err != nil {
			http.Redirect(w, r, "/members?msg=Failed+to+save+face+data", http.StatusSeeOther)
			return
		}

		// Commit transaction
		if err := tx.Commit(); err != nil {
			http.Error(w, "Failed to save data", 500)
			return
		}

		http.Redirect(w, r, "/members?msg=Member+added+with+face+recognition", http.StatusSeeOther)
		return
	}

	// ===== LIST MEMBERS =====
	rows, _ := db.Query(`SELECT id, first_name, last_name, dob, email, gender, country, state, city, address, pincode, phone FROM members`)
	defer rows.Close()
	var members []Member
	for rows.Next() {
		var m Member
		rows.Scan(&m.ID, &m.FirstName, &m.LastName, &m.DOB, &m.Email, &m.Gender, &m.Country,
			&m.State, &m.City, &m.Address, &m.Pincode, &m.Phone)
		members = append(members, m)
	}

	data := struct {
		Members []Member
		Message string
	}{Members: members, Message: r.URL.Query().Get("msg")}

	templates.ExecuteTemplate(w, "admin-members.html", data)
}

func updateMemberHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/members", http.StatusSeeOther)
		return
	}

	r.ParseForm()

	_, err := db.Exec(`
		UPDATE members SET
			first_name=?, last_name=?, dob=?, email=?, gender=?,
			country=?, state=?, city=?, address=?, pincode=?, phone=?
		WHERE id=?
	`,
		r.FormValue("firstname"),
		r.FormValue("lastname"),
		r.FormValue("dob"),
		r.FormValue("email"),
		r.FormValue("gender"),
		r.FormValue("country"),
		r.FormValue("state"),
		r.FormValue("city"),
		r.FormValue("address"),
		r.FormValue("pincode"),
		r.FormValue("phone"),
		r.FormValue("id"),
	)

	if err != nil {
		http.Error(w, "Update failed", 500)
		return
	}

	http.Redirect(w, r, "/members?msg=Member+updated+successfully", http.StatusSeeOther)
}

func deleteMemberHandler(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")

	_, err := db.Exec("DELETE FROM members WHERE id=?", id)
	if err != nil {
		http.Error(w, "Delete failed", 500)
		return
	}

	http.Redirect(w, r, "/members?msg=Member+deleted+successfully", http.StatusSeeOther)
}

// editMemberPage renders the form for editing a member
func editMemberPage(w http.ResponseWriter, r *http.Request) {
	memberID := r.URL.Query().Get("id")
	if memberID == "" {
		http.Redirect(w, r, "/members?msg=Missing+member+ID", http.StatusSeeOther)
		return
	}

	type Member struct {
		ID        int
		FirstName string
		LastName  string
		DOB       string
		Email     string
		Gender    string
		Country   string
		State     string
		City      string
		Address   string
		Pincode   string
		Phone     string
	}

	var m Member
	err := db.QueryRow(`
		SELECT id, first_name, last_name, 
		       COALESCE(dob, ''), 
		       COALESCE(email, ''), 
		       COALESCE(gender, ''), 
		       COALESCE(country, ''), 
		       COALESCE(state, ''), 
		       COALESCE(city, ''), 
		       COALESCE(address, ''), 
		       COALESCE(pincode, ''), 
		       COALESCE(phone, '')
		FROM members
		WHERE id = ?
	`, memberID).Scan(&m.ID, &m.FirstName, &m.LastName, &m.DOB, &m.Email, &m.Gender,
		&m.Country, &m.State, &m.City, &m.Address, &m.Pincode, &m.Phone)

	if err != nil {
		http.Redirect(w, r, "/members?msg=Member+not+found", http.StatusSeeOther)
		return
	}

	if err := templates.ExecuteTemplate(w, "members-edit.html", m); err != nil {
		http.Error(w, "Failed to load template: "+err.Error(), 500)
	}
}

// editMemberHandler processes the form submission
func editMemberHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/members", http.StatusSeeOther)
		return
	}

	memberID := r.FormValue("id")
	if memberID == "" {
		http.Redirect(w, r, "/members?msg=Missing+member+ID", http.StatusSeeOther)
		return
	}

	firstname := r.FormValue("firstname")
	lastname := r.FormValue("lastname")
	dob := r.FormValue("dob")
	email := r.FormValue("email")
	gender := r.FormValue("gender")
	country := r.FormValue("country")
	state := r.FormValue("state")
	city := r.FormValue("city")
	address := r.FormValue("address")
	pincode := r.FormValue("pincode")
	phone := r.FormValue("phone")
	username := r.FormValue("username")

	// Update members table
	_, err := db.Exec(`
		UPDATE members
		SET first_name=?, last_name=?, dob=?, email=?, gender=?, country=?, state=?, city=?, address=?, pincode=?, phone=?
		WHERE id=?
	`, firstname, lastname, dob, email, gender, country, state, city, address, pincode, phone, memberID)

	if err != nil {
		log.Println("Member update error:", err)
		http.Redirect(w, r, "/members?msg=Failed+to+update+member", http.StatusSeeOther)
		return
	}

	// Update the users table if email/username changed
	_, err = db.Exec(`
		UPDATE users
		SET username=?, email=?, phone=?
		WHERE username=?
	`, email, email, phone, username)

	if err != nil {
		log.Println("Users update error:", err)
	}

	http.Redirect(w, r, "/members?msg=Member+updated+successfully", http.StatusSeeOther)
}
func addMemberHandler(w http.ResponseWriter, r *http.Request) {
	type Member struct {
		ID        int
		FirstName string
		LastName  string
		DOB       string
		Email     string
		Gender    string
		Country   string
		State     string
		City      string
		Address   string
		Pincode   string
		Phone     string
	}

	// ===== SHOW ADD MEMBER FORM (GET) =====
	if r.Method == http.MethodGet {
		if err := templates.ExecuteTemplate(w, "members-add.html", nil); err != nil {
			http.Error(w, err.Error(), 500)
		}
		return
	}

	// ===== ADD MEMBER WITH FACE (POST) =====
	r.ParseForm()

	username := r.FormValue("email")
	rawPassword := r.FormValue("pincode")
	faceDescriptor := r.FormValue("face_descriptor")

	// Validate face descriptor
	if faceDescriptor == "" {
		http.Redirect(w, r, "/members-add?msg=Face+registration+required", http.StatusSeeOther)
		return
	}

	hashedPassword, _ := bcrypt.GenerateFromPassword([]byte(rawPassword), bcrypt.DefaultCost)

	// Start transaction
	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "Database error", 500)
		return
	}
	defer tx.Rollback()

	// Insert user
	_, err = tx.Exec(`INSERT INTO users (username, password, email, phone, role) VALUES (?, ?, ?, ?, 'user')`,
		username, hashedPassword, r.FormValue("email"), r.FormValue("phone"))
	if err != nil {
		http.Redirect(w, r, "/members-add?msg=Failed+to+create+user", http.StatusSeeOther)
		return
	}

	// Insert member
	_, err = tx.Exec(`INSERT INTO members 
		(first_name, last_name, dob, email, gender, country, state, city, address, pincode, phone, username)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.FormValue("firstname"), r.FormValue("lastname"), r.FormValue("dob"),
		r.FormValue("email"), r.FormValue("gender"), r.FormValue("country"),
		r.FormValue("state"), r.FormValue("city"), r.FormValue("address"),
		r.FormValue("pincode"), r.FormValue("phone"), username)
	if err != nil {
		http.Redirect(w, r, "/members-add?msg=Failed+to+create+member", http.StatusSeeOther)
		return
	}

	// Insert face descriptor
	_, err = tx.Exec(`INSERT INTO face_data (username, descriptor) VALUES (?, ?)`,
		username, faceDescriptor)
	if err != nil {
		http.Redirect(w, r, "/members-add?msg=Failed+to+save+face+data", http.StatusSeeOther)
		return
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		http.Error(w, "Failed to save data", 500)
		return
	}

	http.Redirect(w, r, "/members?msg=Member+added+with+face+recognition", http.StatusSeeOther)
}

// plansPage displays fitness plana

func plansPage(w http.ResponseWriter, r *http.Request) {
	type Member struct {
		ID        int
		FirstName string
		LastName  string
		DOB       string
		Email     string
		Gender    string
		Country   string
		State     string
		City      string
		Address   string
		Pincode   string
		Phone     string
	}

	// Fetch members from database
	rows, err := db.Query(`
        SELECT id, first_name, last_name, dob, email, gender, 
               country, state, city, address, pincode, phone 
        FROM members 
        ORDER BY id DESC
    `)
	if err != nil {
		log.Println("Query error:", err)
		http.Error(w, "Failed to load members", 500)
		return
	}
	defer rows.Close()

	var members []Member
	for rows.Next() {
		var m Member
		err := rows.Scan(&m.ID, &m.FirstName, &m.LastName, &m.DOB, &m.Email,
			&m.Gender, &m.Country, &m.State, &m.City,
			&m.Address, &m.Pincode, &m.Phone)
		if err != nil {
			log.Println("Scan error:", err)
			continue
		}
		members = append(members, m)
	}

	data := struct {
		Members []Member
	}{
		Members: members,
	}

	templates.ExecuteTemplate(w, "admin-plans.html", data)
}

// API endpoint to get all members as JSON
func apiMembersHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	type Member struct {
		ID        int    `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		DOB       string `json:"dob"`
		Email     string `json:"email"`
		Gender    string `json:"gender"`
		Country   string `json:"country"`
		State     string `json:"state"`
		City      string `json:"city"`
		Address   string `json:"address"`
		Pincode   string `json:"pincode"`
		Phone     string `json:"phone"`
	}

	rows, err := db.Query(`
        SELECT id, 
               COALESCE(first_name, ''),
               COALESCE(last_name, ''),
               COALESCE(dob, ''),
               COALESCE(email, ''),
               COALESCE(gender, ''),
               COALESCE(country, ''),
               COALESCE(state, ''),
               COALESCE(city, ''),
               COALESCE(address, ''),
               COALESCE(pincode, ''),
               COALESCE(phone, '')
        FROM members
        ORDER BY id DESC
    `)

	if err != nil {
		log.Println("API Members query error:", err)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to fetch members",
			"members": []Member{},
		})
		return
	}
	defer rows.Close()

	var members []Member
	for rows.Next() {
		var m Member
		err := rows.Scan(&m.ID, &m.FirstName, &m.LastName, &m.DOB, &m.Email,
			&m.Gender, &m.Country, &m.State, &m.City,
			&m.Address, &m.Pincode, &m.Phone)
		if err != nil {
			log.Println("Scan error:", err)
			continue
		}
		members = append(members, m)
	}

	// Return JSON response
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"members": members,
	})
}

// attendancePage shows member attendance for admin
func attendancePage(w http.ResponseWriter, r *http.Request) {
	type AttendanceRecord struct {
		User string
		Date string
		Time string
	}

	rows, err := db.Query("SELECT username, checkin_time FROM attendance ORDER BY checkin_time DESC")
	if err != nil {
		log.Println("DB Query error:", err)
		http.Error(w, "Failed to fetch attendance", 500)
		return
	}
	defer rows.Close()

	var records []AttendanceRecord
	for rows.Next() {
		var user string
		var ts time.Time
		rows.Scan(&user, &ts)

		manilaTime := toManilaTime(ts)
		records = append(records, AttendanceRecord{
			User: user,
			Date: manilaTime.Format("2006-01-02"),
			Time: manilaTime.Format("15:04:05"),
		})
	}

	data := struct {
		User       string
		Section    string
		Attendance []AttendanceRecord
	}{User: "Admin", Section: "attendance", Attendance: records}

	templates.ExecuteTemplate(w, "admin-attendance.html", data)
}

// calculatePenalty computes penalty for overdue bills
func calculatePenalty(endDate string, baseAmount float64, currentPenalty float64) float64 {
	const PENALTY_PER_DAY = 25.0

	// Parse end date
	layout := "2006-01-02"
	dueDate, err := time.Parse(layout, endDate)
	if err != nil {
		log.Println("Error parsing end date:", err)
		return currentPenalty
	}

	// Get current date in Manila timezone
	today := now().Truncate(24 * time.Hour)
	dueDateManila := dueDate.In(loc)

	// Calculate days overdue
	daysOverdue := int(today.Sub(dueDateManila).Hours() / 24)

	// No penalty if not yet due or paid
	if daysOverdue <= 0 {
		return 0.0
	}

	// Calculate penalty
	penalty := float64(daysOverdue) * PENALTY_PER_DAY

	return penalty
}

// billingPage displays billing records
func billingPage(w http.ResponseWriter, r *http.Request) {
	type Bill struct {
		ID            int
		User          string
		Amount        float64
		PenaltyAmount float64
		TotalAmount   float64
		Plan          string
		StartDate     string
		EndDate       string
		Status        string
		Method        string
		PaidAt        string
		DaysOverdue   int
	}

	type Member struct {
		ID        int
		FirstName string
		LastName  string
		Email     string
	}

	// ===== CREATE BILLING =====
	if r.Method == http.MethodPost {
		r.ParseForm()

		username := r.FormValue("username")

		// ✅ Validate: check if username exists in users table
		var exists int
		err := db.QueryRow("SELECT COUNT(*) FROM users WHERE username = ?", username).Scan(&exists)
		if err != nil || exists == 0 {
			log.Printf("Billing insert rejected: username '%s' not found in users table", username)
			http.Redirect(w, r, "/billing?msg=Member+not+found", http.StatusSeeOther)
			return
		}

		amountFloat, _ := strconv.ParseFloat(r.FormValue("amount"), 64)

		_, err = db.Exec(`
			INSERT INTO billing (username, amount, penalty_amount, period, start_date, end_date, status)
			VALUES (?, ?, 0.00, ?, ?, ?, 'Unpaid')
		`,
			username,
			amountFloat,
			r.FormValue("period"),
			r.FormValue("start_date"),
			r.FormValue("end_date"),
		)

		if err != nil {
			log.Println("Billing insert error:", err)
			http.Error(w, "Failed to create billing", 500)
			return
		}

		// Send email asynchronously
		go func() {
			err := sendBillingEmail(
				username,
				username,
				int(amountFloat),
				r.FormValue("period"),
				r.FormValue("start_date"),
				r.FormValue("end_date"),
			)
			if err != nil {
				log.Println("Failed to send billing email:", err)
			}
		}()

		http.Redirect(w, r, "/billing?msg=Billing+created+successfully", http.StatusSeeOther)
		return
	}

	// ===== FETCH MEMBERS FOR DROPDOWN =====
	memberRows, err := db.Query(`
		SELECT id, first_name, last_name, email 
		FROM members 
		ORDER BY first_name ASC
	`)
	if err != nil {
		log.Println("Members query error:", err)
		http.Error(w, "Failed to load members", 500)
		return
	}
	defer memberRows.Close()

	var members []Member
	for memberRows.Next() {
		var m Member
		memberRows.Scan(&m.ID, &m.FirstName, &m.LastName, &m.Email)
		members = append(members, m)
	}

	// ===== FETCH ALL BILLING RECORDS =====
	rows, err := db.Query(`
		SELECT 
			id,
			username,
			amount,
			COALESCE(penalty_amount, 0.00) as penalty_amount,
			period,
			COALESCE(start_date, ''),
			COALESCE(end_date, ''),
			status,
			COALESCE(payment_method, ''),
			paid_at
		FROM billing
		ORDER BY id DESC
	`)
	if err != nil {
		log.Println("Billing query error:", err)
		http.Error(w, "Failed to load billing records", 500)
		return
	}
	defer rows.Close()

	var bills []Bill

	for rows.Next() {
		var b Bill
		var paidAt sql.NullTime

		rows.Scan(
			&b.ID,
			&b.User,
			&b.Amount,
			&b.PenaltyAmount,
			&b.Plan,
			&b.StartDate,
			&b.EndDate,
			&b.Status,
			&b.Method,
			&paidAt,
		)

		// ✅ CALCULATE PENALTY FOR UNPAID BILLS
		if b.Status == "Unpaid" && b.EndDate != "" {
			newPenalty := calculatePenalty(b.EndDate, b.Amount, b.PenaltyAmount)

			if newPenalty != b.PenaltyAmount {
				_, err := db.Exec(`
					UPDATE billing 
					SET penalty_amount = ? 
					WHERE id = ?
				`, newPenalty, b.ID)

				if err != nil {
					log.Println("Penalty update error:", err)
				} else {
					b.PenaltyAmount = newPenalty
				}
			}
		}

		// Calculate total amount (base + penalty)
		b.TotalAmount = b.Amount + b.PenaltyAmount

		// Calculate days overdue
		if b.Status == "Unpaid" && b.EndDate != "" {
			layout := "2006-01-02"
			dueDate, err := time.Parse(layout, b.EndDate)
			if err == nil {
				today := now().Truncate(24 * time.Hour)
				daysOverdue := int(today.Sub(dueDate.In(loc)).Hours() / 24)
				if daysOverdue > 0 {
					b.DaysOverdue = daysOverdue
				}
			}
		}

		if paidAt.Valid {
			b.PaidAt = toManilaTime(paidAt.Time).Format("2006-01-02 15:04:05")
		}

		bills = append(bills, b)
	}

	// ===== PASS BOTH BILLS AND MEMBERS TO TEMPLATE =====
	data := struct {
		Bills   []Bill
		Members []Member
		Message string
	}{
		Bills:   bills,
		Members: members,
		Message: r.URL.Query().Get("msg"),
	}

	if err := templates.ExecuteTemplate(w, "admin-billing.html", data); err != nil {
		log.Println("Template error:", err)
		http.Error(w, "Failed to render template", 500)
	}
}

func sendBillingEmail(toEmail, username string, amount int, plan, startDate, endDate string) error {
	from := "glensssg@gmail.com"
	password := "ueaejehhkllpvlgv"
	host := "smtp.gmail.com"
	port := "587"

	subject := "New Billing Notification"
	body := fmt.Sprintf("Hello %s,\n\nYou have a new billing for your %s plan.\nAmount Due: ₱%d\nPeriod: %s to %s\n\nPlease settle your payment on time.\n\nThank you!",
		username, plan, amount, startDate, endDate)

	message := []byte("Subject: " + subject + "\r\n\r\n" + body + "\r\n")

	auth := smtp.PlainAuth("", from, password, host)
	return smtp.SendMail(host+":"+port, auth, from, []string{toEmail}, message)
}

// profilePage displays user profile
func profilePage(w http.ResponseWriter, r *http.Request) {
	user := r.URL.Query().Get("user")
	var name, email, phone string
	db.QueryRow("SELECT username, email, phone FROM users WHERE username = ?", user).Scan(&name, &email, &phone)

	data := struct {
		Name  string
		Email string
		Phone string
	}{Name: name, Email: email, Phone: phone}

	templates.ExecuteTemplate(w, "admin-profile.html", data)
}

// coachesPage handles coach management
func coachesPage(w http.ResponseWriter, r *http.Request) {
	type Coach struct {
		ID             int
		FirstName      string
		LastName       string
		Specialization string
		Phone          string
		Email          string
		HireDate       string
		Status         string
	}

	if r.Method == http.MethodPost {
		r.ParseForm()
		db.Exec(`INSERT INTO coaches (first_name, last_name, specialization, phone, email, hire_date, status)
			VALUES (?, ?, ?, ?, ?, ?, 'Active')`,
			r.FormValue("firstname"), r.FormValue("lastname"), r.FormValue("specialization"),
			r.FormValue("phone"), r.FormValue("email"), r.FormValue("hiredate"))

		http.Redirect(w, r, "/coaches?msg=Coach+added+successfully", http.StatusSeeOther)
		return
	}

	rows, _ := db.Query("SELECT id, first_name, last_name, specialization, phone, email, hire_date, status FROM coaches")
	defer rows.Close()

	var coaches []Coach
	for rows.Next() {
		var c Coach
		rows.Scan(&c.ID, &c.FirstName, &c.LastName, &c.Specialization, &c.Phone, &c.Email, &c.HireDate, &c.Status)
		coaches = append(coaches, c)
	}

	data := struct {
		Coaches []Coach
		Message string
	}{Coaches: coaches, Message: r.URL.Query().Get("msg")}

	templates.ExecuteTemplate(w, "admin-coaches.html", data)
}

// checkInHandler records member attendance
func checkInHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	user := r.FormValue("user")
	if user == "" {
		http.Error(w, "Missing user", http.StatusBadRequest)
		return
	}

	todayManila := now().Format("2006-01-02")

	var lastCheckin time.Time
	err := db.QueryRow(
		"SELECT checkin_time FROM attendance WHERE username=? ORDER BY checkin_time DESC LIMIT 1",
		user,
	).Scan(&lastCheckin)

	if err == nil {
		lastCheckinManila := toManilaTime(lastCheckin).Format("2006-01-02")
		if lastCheckinManila == todayManila {
			http.Redirect(w, r,
				"/dashboard?user="+user+"&section=attendance&msg=Already+checked+in+today",
				http.StatusSeeOther,
			)
			return
		}
	}

	currentTime := now()
	_, err = db.Exec(
		"INSERT INTO attendance (username, checkin_time) VALUES (?, ?)",
		user, currentTime,
	)

	if err != nil {
		log.Println("Attendance insert error:", err)
		http.Error(w, "Failed to check in", 500)
		return
	}

	http.Redirect(
		w,
		r,
		"/dashboard?user="+user+"&role=user&section=attendance&msg=Checked+in+successfully",
		http.StatusSeeOther,
	)
}

func editCoachPage(w http.ResponseWriter, r *http.Request) {
	coachID := r.URL.Query().Get("id")
	if coachID == "" {
		http.Redirect(w, r, "/coaches?msg=Missing+coach+ID", http.StatusSeeOther)
		return
	}

	type Coach struct {
		ID             int
		FirstName      string
		LastName       string
		DOB            string
		Email          string
		Gender         string
		Phone          string
		Specialization string
		Experience     string
		Certification  string
		Country        string
		State          string
		City           string
		Address        string
		Pincode        string
		HireDate       string
	}

	var c Coach

	err := db.QueryRow(`
		SELECT id, 
		       COALESCE(first_name, ''), 
		       COALESCE(last_name, ''),
		       COALESCE(phone, ''),
		       COALESCE(email, ''),
		       COALESCE(specialization, ''),
		       COALESCE(hire_date, '')
		FROM coaches
		WHERE id = ?
	`, coachID).Scan(
		&c.ID,
		&c.FirstName,
		&c.LastName,
		&c.Phone,
		&c.Email,
		&c.Specialization,
		&c.HireDate,
	)

	if err != nil {
		http.Error(w, "Coach not found: "+err.Error(), 404)
		return
	}

	if err := templates.ExecuteTemplate(w, "coaches-edit.html", c); err != nil {
		http.Error(w, "Failed to load template: "+err.Error(), 500)
	}
}

func updateCoachHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/coaches", http.StatusSeeOther)
		return
	}

	r.ParseForm()

	_, err := db.Exec(`
		UPDATE coaches SET
			first_name=?, 
			last_name=?, 
			phone=?, 
			email=?, 
			specialization=?,
			hire_date=?
		WHERE id=?
	`,
		r.FormValue("firstname"),
		r.FormValue("lastname"),
		r.FormValue("phone"),
		r.FormValue("email"),
		r.FormValue("specialization"),
		r.FormValue("hiredate"),
		r.FormValue("id"),
	)

	if err != nil {
		http.Error(w, "Update failed: "+err.Error(), 500)
		return
	}

	http.Redirect(w, r, "/coaches?msg=Coach+updated+successfully", http.StatusSeeOther)
}

func deleteCoachHandler(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")

	_, err := db.Exec("DELETE FROM coaches WHERE id=?", id)
	if err != nil {
		http.Error(w, "Delete failed", 500)
		return
	}

	http.Redirect(w, r, "/coaches?msg=Coach+deleted+successfully", http.StatusSeeOther)
}

/*
==========================================================================
                    FACE RECOGNITION HANDLERS (NEW)
==========================================================================
*/

// faceCheckinPage renders the face check-in page for members
func faceCheckinPage(w http.ResponseWriter, r *http.Request) {
	if err := templates.ExecuteTemplate(w, "face-checkin.html", nil); err != nil {
		http.Error(w, err.Error(), 500)
	}
}

// faceGetAll returns all registered faces for recognition
func faceGetAll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Invalid request method",
		})
		return
	}

	rows, err := db.Query("SELECT id, name FROM members")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Database query failed",
		})
		return
	}
	defer rows.Close()

	var users []map[string]interface{}
	for rows.Next() {
		var id int
		var name string

		if err := rows.Scan(&id, &name); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": false,
				"message": "Failed to scan row",
			})
			return
		}

		users = append(users, map[string]interface{}{
			"id":   id,
			"name": name,
		})
	}

	if err := rows.Err(); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Error iterating rows",
		})
		return
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"users":   users,
	})
}

// faceCheckinSave records attendance via face recognition
func faceCheckinSave(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var data struct {
		Username string `json:"username"`
	}

	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   "Invalid data",
		})
		return
	}

	// Get Manila timezone
	todayManila := now().Format("2006-01-02")

	// Check if already checked in today
	var count int
	db.QueryRow(`
		SELECT COUNT(*) FROM attendance 
		WHERE username = ? AND DATE(checkin_time) = ?
	`, data.Username, todayManila).Scan(&count)

	if count > 0 {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   "Already checked in today",
		})
		return
	}

	// Insert attendance
	nowManila := now()
	_, err := db.Exec(`INSERT INTO attendance (username, checkin_time) 
	VALUES (?, ?)
`, data.Username, nowManila)

	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Check-in successful!",
	})
}

/*
	USER HANDLERS

==========================================================================
*/
func userDashboardPage(w http.ResponseWriter, r *http.Request) {
	user := r.URL.Query().Get("user")
	section := r.URL.Query().Get("section")
	msg := r.URL.Query().Get("msg")
	if user == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	type Record struct {
		Date string
		Time string
	}
	type Bill struct {
		ID            int
		Amount        float64
		PenaltyAmount float64 // ✅ ADD THIS
		TotalAmount   float64 // ✅ ADD THIS
		Status        string
	}
	type Coach struct {
		Name           string
		Specialization string
		Phone          string
		Email          string
		IsBooked       bool
	}

	data := struct {
		User           string
		Section        string
		Attendance     []Record
		Bills          []Bill
		Coaches        []Coach
		Message        string
		CheckedInToday bool
	}{
		User:    user,
		Section: section,
		Message: msg,
	}

	switch section {

	// ================= ATTENDANCE =================
	case "attendance":

		todayManila := now().Format("2006-01-02")

		var count int
		_ = db.QueryRow(`
		SELECT COUNT(*) 
		FROM attendance 
		WHERE username = ? 
		AND DATE(checkin_time) = ?
	`, user, todayManila).Scan(&count)

		if count > 0 {
			data.CheckedInToday = true
		}

		rows, err := db.Query(`
		SELECT checkin_time 
		FROM attendance 
		WHERE username = ? 
		ORDER BY checkin_time DESC
	`, user)
		if err != nil {
			log.Println("Attendance error:", err)
			break
		}
		defer rows.Close()

		for rows.Next() {
			var ts time.Time
			rows.Scan(&ts)

			manilaTime := toManilaTime(ts)
			data.Attendance = append(data.Attendance, Record{
				Date: manilaTime.Format("2006-01-02"),
				Time: manilaTime.Format("15:04:05"),
			})
		}

	// ================= BILLING ================= ✅ ADD THIS ENTIRE SECTION
	case "billing":
		rows, err := db.Query(`
        SELECT id, amount, COALESCE(penalty_amount, 0.00) as penalty, 
               end_date, status
        FROM billing
        WHERE username = ?
        ORDER BY id DESC
    `, user)
		if err != nil {
			log.Println("Billing error:", err)
			break
		}
		defer rows.Close()

		for rows.Next() {
			var b Bill
			var endDate string

			// ✅ Scan kasama na yung penalty at end_date
			rows.Scan(&b.ID, &b.Amount, &b.PenaltyAmount, &endDate, &b.Status)

			// ✅ Kung UNPAID, calculate updated penalty
			if b.Status == "Unpaid" && endDate != "" {
				newPenalty := calculatePenalty(endDate, b.Amount, b.PenaltyAmount)

				// Update penalty sa database kung nagbago
				if newPenalty != b.PenaltyAmount {
					db.Exec(`
                    UPDATE billing 
                    SET penalty_amount = ? 
                    WHERE id = ?
                `, newPenalty, b.ID)

					b.PenaltyAmount = newPenalty
				}
			}

			// ✅ Calculate total amount
			b.TotalAmount = b.Amount + b.PenaltyAmount

			data.Bills = append(data.Bills, b)
		}

	// ================= COACHES =================
	case "coaches":

		rows, err := db.Query(`
        SELECT first_name, last_name, specialization, phone, email, 
               COALESCE(is_booked, 0) as is_booked
        FROM coaches
    `)
		if err != nil {
			log.Println("Coaches error:", err)
			break
		}
		defer rows.Close()

		for rows.Next() {
			var c Coach
			var fname, lname string
			var isBooked bool

			rows.Scan(&fname, &lname, &c.Specialization, &c.Phone, &c.Email, &isBooked)
			c.Name = fname + " " + lname
			c.IsBooked = isBooked

			data.Coaches = append(data.Coaches, c)
		}
	}

	if err := templates.ExecuteTemplate(w, "user-dashboard.html", data); err != nil {
		log.Println("Template error:", err)
		http.Error(w, "Failed to render page", 500)
	}
}

func BookCoach(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}

	var req struct {
		Username    string `json:"username"`
		CoachName   string `json:"coach_name"`
		BookingDate string `json:"booking_date"`
		BookingTime string `json:"booking_time"`
		Notes       string `json:"notes"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Invalid request body",
		})
		return
	}

	// 🔒 CHECK if coach already booked
	var isBooked bool
	err := db.QueryRow(`
		SELECT is_booked FROM coaches 
		WHERE CONCAT(first_name, ' ', last_name) = ?
	`, req.CoachName).Scan(&isBooked)

	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Coach not found",
		})
		return
	}

	if isBooked {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Coach is already booked",
		})
		return
	}

	// 📝 SAVE booking - FIXED COLUMN NAMES
	_, err = db.Exec(`
		INSERT INTO coach_bookings 
		(username, coach_name, booking_date, booking_time, notes, status)
		VALUES (?, ?, ?, ?, ?, 'Pending')
	`,
		req.Username,
		req.CoachName,
		req.BookingDate,
		req.BookingTime,
		req.Notes,
	)

	if err != nil {
		log.Println("Booking INSERT error:", err)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to save booking: " + err.Error(),
		})
		return
	}

	// 🚫 MARK coach as unavailable
	_, err = db.Exec(`
		UPDATE coaches 
		SET is_booked = TRUE 
		WHERE CONCAT(first_name, ' ', last_name) = ?
	`, req.CoachName)

	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to update coach status",
		})
		return
	}

	// ✅ SUCCESS
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Coach booked successfully",
	})
}

func userAttendancePage(user string, data *struct {
	User       string
	Section    string
	Attendance []struct{ Date, Time string }
	Bills      []struct {
		Amount int
		Status string
	}
	Coaches        []struct{ Name, Specialization, Phone, Email string }
	Message        string
	CheckedInToday bool
}) {
	todayManila := now().Format("2006-01-02")
	var count int

	_ = db.QueryRow(`
	SELECT COUNT(*)
	FROM attendance
	WHERE username = ?
	AND DATE(checkin_time) = ?
`, user, todayManila).Scan(&count)

	if count > 0 {
		data.CheckedInToday = true
	}

	rows, err := db.Query(`
	SELECT checkin_time
	FROM attendance
	WHERE username = ?
	ORDER BY checkin_time DESC
`, user)
	if err != nil {
		log.Println("Attendance error:", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var ts time.Time
		rows.Scan(&ts)

		manilaTime := toManilaTime(ts)
		data.Attendance = append(data.Attendance, struct {
			Date string
			Time string
		}{
			Date: manilaTime.Format("2006-01-02"),
			Time: manilaTime.Format("15:04:05"),
		})
	}
}

func FaceCheckin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// ✅ Allow only POST
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Invalid request method",
		})
		return
	}

	// ✅ Get authenticated user
	userID := r.URL.Query().Get("user")
	if userID == "" {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "User not authenticated",
		})
		return
	}

	// ✅ Ensure uploads directory exists
	_ = os.MkdirAll("uploads", 0755)

	// ✅ Parse multipart form (10MB limit)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to parse form",
		})
		return
	}

	// ✅ Read image (FormData key must be "image")
	file, _, err := r.FormFile("image")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Image is required",
		})
		return
	}
	defer file.Close()

	// ✅ Create temp image file
	tempFile, err := os.CreateTemp("uploads", "face-*.jpg")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to create temp file",
		})
		return
	}
	defer func() {
		tempFile.Close()
		os.Remove(tempFile.Name()) // cleanup
	}()

	// ✅ Save uploaded image
	if _, err := io.Copy(tempFile, file); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to save image",
		})
		return
	}

	imagePath := tempFile.Name()

	// 🧠 Extract face embedding from uploaded image
	inputEmbedding, err := ExtractFaceEmbeddingFromFile(imagePath)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "No face detected",
		})
		return
	}

	// 🧠 Get registered user face embedding
	userEmbedding, err := GetUserFaceEmbedding(userID)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "User face not registered",
		})
		return
	}

	// ❌ Face mismatch
	if !CompareFaces(inputEmbedding, userEmbedding) {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Face not recognized",
		})
		return
	}

	// ❌ Already checked in
	if AlreadyCheckedInToday(userID) {
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Already checked in today",
		})
		return
	}

	// ✅ Save attendance
	if err := SaveAttendance(userID); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to save attendance",
		})
		return
	}

	// ✅ SUCCESS
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Face Check-in successful",
	})
}

// Dummy face embedding extraction function to keep flow working.
// Replace with your actual implementation.
func ExtractFaceEmbeddingFromFile(imagePath string) ([]float64, error) {
	embedding := make([]float64, 128) // dummy embedding
	return embedding, nil
}

func ConfirmPayment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Method not allowed",
		})
		return
	}

	// Ang billing_id dito ay dapat match sa JSON.stringify sa itaas
	var req struct {
		BillingID     int    `json:"billing_id"`
		PaymentMethod string `json:"payment_method"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Println("JSON Decode Error:", err)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Invalid request format",
		})
		return
	}

	// UPDATE QUERY - Dito na magbabago ang status sa database
	// Gamitin ang time.Now() para sa paid_at column
	result, err := db.Exec(`
        UPDATE billing 
        SET status = 'Paid', 
            payment_method = ?,
            paid_at = ?
        WHERE id = ?
    `, req.PaymentMethod, time.Now(), req.BillingID)

	if err != nil {
		log.Println("Database Error:", err)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "Failed to update database",
		})
		return
	}

	// I-verify kung may nabago ba talagang record
	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		log.Printf("Warning: No record found for ID %d", req.BillingID)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "No billing record found with that ID",
		})
		return
	}

	// Success response
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Payment confirmed successfully",
	})
}

/*
==========================================================================
                    FORGOT PASSWORD HANDLERS
==========================================================================
*/

// generateToken creates a secure random token
func generateToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// forgotPasswordPage renders the forgot password form
func forgotPasswordPage(w http.ResponseWriter, r *http.Request) {
	message := r.URL.Query().Get("msg")
	data := struct{ Message string }{Message: message}

	if err := templates.ExecuteTemplate(w, "forgot-password.html", data); err != nil {
		http.Error(w, "Template not found", 500)
		return
	}
}

// forgotPasswordHandler processes the forgot password request
func forgotPasswordHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/forgot-password", http.StatusSeeOther)
		return
	}

	email := r.FormValue("email")
	if email == "" {
		http.Redirect(w, r, "/forgot-password?msg=Please+enter+your+email", http.StatusSeeOther)
		return
	}

	// Check if email exists in users table
	var username, dbEmail string
	err := db.QueryRow("SELECT username, email FROM users WHERE email = ?", email).Scan(&username, &dbEmail)
	if err != nil {
		log.Println("Email lookup error:", err)
		// Don't reveal if email exists or not for security
		http.Redirect(w, r, "/forgot-password?msg=If+your+email+is+registered,+a+reset+link+has+been+sent", http.StatusSeeOther)
		return
	}

	// Generate reset token
	token, err := generateToken()
	if err != nil {
		log.Println("Token generation error:", err)
		http.Redirect(w, r, "/forgot-password?msg=Something+went+wrong,+try+again", http.StatusSeeOther)
		return
	}

	// ✅ Use UTC time — consistent with MySQL NOW()
	expiry := time.Now().UTC().Add(1 * time.Hour)

	// Save token to database
	_, err = db.Exec(`
		UPDATE users 
		SET reset_token = ?, reset_token_expiry = ? 
		WHERE email = ?
	`, token, expiry, email)
	if err != nil {
		log.Println("Token save error:", err)
		http.Redirect(w, r, "/forgot-password?msg=Something+went+wrong,+try+again", http.StatusSeeOther)
		return
	}

	// Send reset email
	// ✅ I-URL encode ang token para safe sa email links
	resetLink := "http://localhost:8080/reset-password?token=" + url.QueryEscape(token)
	go func() {
		err := sendResetEmail(dbEmail, username, resetLink)
		if err != nil {
			log.Println("Failed to send reset email:", err)
		}
	}()

	http.Redirect(w, r, "/forgot-password?msg=Reset+link+sent+to+your+email", http.StatusSeeOther)
}

func resetPasswordPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	message := r.URL.Query().Get("msg")

	if token == "" {
		http.Redirect(w, r, "/?msg=Invalid+reset+link", http.StatusSeeOther)
		return
	}

	// ✅ I-scan as string, hindi time.Time
	var username, expiryStr string
	err := db.QueryRow(`
        SELECT username, reset_token_expiry
        FROM users 
        WHERE reset_token = ?
    `, token).Scan(&username, &expiryStr)

	if err != nil {
		log.Println("Reset token lookup error:", err)
		http.Redirect(w, r, "/?msg=Invalid+or+expired+reset+link", http.StatusSeeOther)
		return
	}

	// ✅ Parse ang expiry string
	expiry, err := time.Parse("2006-01-02 15:04:05", expiryStr)
	if err != nil {
		log.Println("Expiry parse error:", err)
		http.Redirect(w, r, "/?msg=Invalid+or+expired+reset+link", http.StatusSeeOther)
		return
	}

	// ✅ I-check kung expired na
	if time.Now().UTC().After(expiry) {
		db.Exec("UPDATE users SET reset_token = NULL, reset_token_expiry = NULL WHERE reset_token = ?", token)
		http.Redirect(w, r, "/?msg=Reset+link+has+expired,+please+try+again", http.StatusSeeOther)
		return
	}

	data := struct {
		Token   string
		Message string
	}{Token: token, Message: message}

	if err := templates.ExecuteTemplate(w, "reset-password.html", data); err != nil {
		http.Error(w, "Template not found", 500)
	}
}

func resetPasswordHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	token := r.FormValue("token")
	newPassword := r.FormValue("password")
	confirmPassword := r.FormValue("confirm_password")

	if token == "" {
		http.Redirect(w, r, "/?msg=Invalid+reset+link", http.StatusSeeOther)
		return
	}

	if newPassword != confirmPassword {
		http.Redirect(w, r, "/reset-password?token="+token+"&msg=Passwords+do+not+match", http.StatusSeeOther)
		return
	}

	if len(newPassword) < 6 {
		http.Redirect(w, r, "/reset-password?token="+token+"&msg=Password+must+be+at+least+6+characters", http.StatusSeeOther)
		return
	}

	// Scan username and expiry from DB
	var username string
	var expiry sql.NullTime
	err := db.QueryRow(`SELECT username, reset_token_expiry FROM users WHERE reset_token = ?`, token).Scan(&username, &expiry)

	if err != nil || !expiry.Valid {
		log.Println("Token validation error:", err)
		http.Redirect(w, r, "/?msg=Invalid+or+expired+reset+link", http.StatusSeeOther)
		return
	}

	// Check if expired
	if time.Now().UTC().After(expiry.Time) {
		db.Exec("UPDATE users SET reset_token = NULL, reset_token_expiry = NULL WHERE reset_token = ?", token)
		http.Redirect(w, r, "/?msg=Reset+link+has+expired,+please+try+again", http.StatusSeeOther)
		return
	}

	// Hash new password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		http.Redirect(w, r, "/reset-password?token="+token+"&msg=Something+went+wrong", http.StatusSeeOther)
		return
	}

	// Update password in DB
	_, err = db.Exec(`
		UPDATE users 
		SET password = ?, reset_token = NULL, reset_token_expiry = NULL 
		WHERE reset_token = ?
	`, hashedPassword, token)

	if err != nil {
		log.Println("Password reset error:", err)
		http.Redirect(w, r, "/reset-password?token="+token+"&msg=Failed+to+reset+password", http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, "/?msg=Password+reset+successful!+You+can+now+login", http.StatusSeeOther)
}

// sendResetEmail sends the password reset email
func sendResetEmail(toEmail, username, resetLink string) error {
	from := "glensssg@gmail.com"
	password := "ueaejehhkllpvlgv"
	host := "smtp.gmail.com"
	port := "587"

	subject := "Password Reset Request"
	body := fmt.Sprintf(
		"Hello %s,\n\nWe received a request to reset your password.\n\nClick the link below to reset it:\n%s\n\nThis link will expire in 1 hour.\n\nIf you did not request this, please ignore this email.\n\nThank you!",
		username, resetLink,
	)

	message := []byte("Subject: " + subject + "\r\n\r\n" + body + "\r\n")
	auth := smtp.PlainAuth("", from, password, host)
	return smtp.SendMail(host+":"+port, auth, from, []string{toEmail}, message)
}
