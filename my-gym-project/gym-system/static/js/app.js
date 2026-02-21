// Biboy Fitness - Application JavaScript

// Toggle password visibility
function togglePassword() {
    let pass = document.getElementById("password");
    if (pass) {
        pass.type = pass.type === "password" ? "text" : "password";
    }
}

// Confirm delete action
function confirmDelete(name) {
    return confirm("Are you sure you want to delete " + name + "?");
}

// Format currency display
function formatCurrency(amount) {
    return new Intl.NumberFormat('en-PH', {
        style: 'currency',
        currency: 'PHP'
    }).format(amount);
}

// Initialize on page load
document.addEventListener('DOMContentLoaded', function() {
    console.log('Biboy Fitness App Loaded');
});
