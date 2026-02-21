package main

import (
	"database/sql"
	"fmt"
	"log"
	"mime/multipart"
	"net/http"
	"time"

	"golang-project/database"

	_ "github.com/go-sql-driver/mysql"
)

// Global variables
var db *sql.DB

// init runs automatically before main()
func init() {
	var err error
	loc, err = time.LoadLocation("Asia/Manila")
	if err != nil {
		log.Fatal("ERROR: Failed to load Manila timezone:", err)
	}
	fmt.Println("✓ Manila timezone loaded successfully")
}

// ================= FACE RECOGNITION STUBS =================

// TEMP ONLY – papalitan natin ng real face recognition later

func ExtractFaceEmbedding(file multipart.File) ([]float64, error) {
	// TODO: integrate Python/OpenCV
	return []float64{0.1, 0.2, 0.3}, nil
}

func GetUserFaceEmbedding(userID string) ([]float64, error) {
	// TODO: fetch from database
	return []float64{0.1, 0.2, 0.3}, nil
}

func CompareFaces(a, b []float64) bool {
	// TEMP: always true (for testing)
	return true
}

func AlreadyCheckedInToday(userID string) bool {
	today := time.Now().In(loc).Format("2006-01-02")

	var count int
	err := db.QueryRow(`
		SELECT COUNT(*)
		FROM attendance
		WHERE username = ?
		  AND DATE(CONVERT_TZ(checkin_time,'+00:00','+08:00')) = ?
	`, userID, today).Scan(&count)

	if err != nil {
		log.Println("AlreadyCheckedInToday error:", err)
		return false
	}

	return count > 0
}

func SaveAttendance(userID string) error {
	checkinTime := time.Now().In(loc)

	_, err := db.Exec(`
		INSERT INTO attendance (username, checkin_time)
		VALUES (?, ?)
	`, userID, checkinTime)

	if err != nil {
		log.Println("SaveAttendance error:", err)
	}

	return err
}

func main() {
	// Connect to MySQL
	var err error
	db, err = sql.Open("mysql", "root:@tcp(127.0.0.1:3306)/testdb")
	if err != nil {
		log.Fatal("ERROR: Database open failed:", err)
	}
	defer db.Close()

	// Test connection
	if err = db.Ping(); err != nil {
		log.Fatal("ERROR: Database ping failed:", err)
	}

	// Share DB with other packages
	database.DB = db

	fmt.Println("✓ Connected to database!")
	fmt.Printf("✓ Current Manila time: %s\n\n", time.Now().In(loc).Format("2006-01-02 15:04:05"))

	// STATIC FILES
	http.Handle("/static/",
		http.StripPrefix("/static/",
			http.FileServer(http.Dir("static"))))

	// ROUTES - AUTH
	http.HandleFunc("/", loginPage)
	http.HandleFunc("/login", loginHandler)
	http.HandleFunc("/register", registerPage)
	http.HandleFunc("/register_submit", registerHandler)

	// ROUTES - DASHBOARD
	http.HandleFunc("/dashboard", dashboardPage)
	http.HandleFunc("/user-dashboard", userDashboardPage)

	// ROUTES - MEMBERS
	http.HandleFunc("/members", membersPage)
	http.HandleFunc("/members-add", addMemberHandler)
	http.HandleFunc("/members-edit", editMemberPage)
	http.HandleFunc("/members-update", updateMemberHandler)
	http.HandleFunc("/members-delete", deleteMemberHandler)
	http.HandleFunc("/api/members", apiMembersHandler)

	// ROUTES - COACHES
	http.HandleFunc("/coaches", coachesPage)
	http.HandleFunc("/coaches-edit", editCoachPage)
	http.HandleFunc("/coaches-update", updateCoachHandler)
	http.HandleFunc("/coaches-delete", deleteCoachHandler)

	// ROUTES - ADMIN
	http.HandleFunc("/plans", plansPage)
	http.HandleFunc("/attendance", attendancePage)
	http.HandleFunc("/billing", billingPage)

	// ROUTES - USER
	http.HandleFunc("/check-in", checkInHandler)
	http.HandleFunc("/api/book-coach", BookCoach)
	http.HandleFunc("/api/confirm-payment", ConfirmPayment)

	// ✅ FACE RECOGNITION ROUTES - ORGANIZED
	http.HandleFunc("/face-page", faceCheckinPage)         // HTML page for face recognition UI
	http.HandleFunc("/api/face-checkin", FaceCheckin)      // API endpoint for image upload
	http.HandleFunc("/face-get-all", faceGetAll)           // API to get all registered faces
	http.HandleFunc("/face-checkin-save", faceCheckinSave) // API to save face check-in (if you have this)

	http.HandleFunc("/forgot-password", forgotPasswordPage)
	http.HandleFunc("/forgot-password/send", forgotPasswordHandler)
	http.HandleFunc("/reset-password", resetPasswordPage)
	http.HandleFunc("/reset-password/save", resetPasswordHandler)

	fmt.Println("🚀 Server running at: http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", nil))

}
