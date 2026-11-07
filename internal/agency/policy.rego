package agency

valid_level(level, minimum) if {
 level >= minimum
 level >= 0
 level <= 3
}

needs_evidence if { input.required.ial > 0 }
needs_evidence if { input.required.aal > 0 }
needs_evidence if { input.required.fal > 0 }
needs_evidence if { input.required.max_age > 0 }

evidence_ok if { not needs_evidence }
evidence_ok if {
 input.proof.validated
}

fresh if { input.required.max_age == 0 }
fresh if {
 input.proof.has_auth_time
 input.proof.age >= 0
 input.proof.age < input.required.max_age
}

assurance_ok if {
 input.required.csp_accepted
 valid_level(input.proof.ial, input.required.ial)
 valid_level(input.proof.aal, input.required.aal)
 valid_level(input.proof.fal, input.required.fal)
 evidence_ok
 fresh
}

supported := {"status", "view_status", "request_access", "read_request", "cancel_request", "information_handoff", "launch", "view_resource", "logout"}
owner_actions := {"read_request", "cancel_request", "information_handoff", "logout"}
status_actions := {"status", "view_status"}

expired if { input.grant == "expired" }
expired if { input.expires_at > 0; input.expires_at <= input.now }

decision := {"effect":"deny", "reason":"principal_required"} if {
 input.subject == ""
} else := {"effect":"deny", "reason":"wrong_resource"} if {
 input.service_id != input.resource
} else := {"effect":"deny", "reason":"unsupported_action"} if {
 not input.action in supported
} else := {"effect":"assurance_required", "reason":"assurance_required"} if {
 not assurance_ok
} else := {"effect":"allow", "reason":"owner_operation"} if {
 input.action in owner_actions
} else := {"effect":"allow", "reason":"request_permitted"} if {
 input.action == "request_access"
} else := {"effect":"deny", "reason":"grant_expired"} if {
 expired
} else := {"effect":"deny", "reason":"grant_not_started"} if {
 input.grant == "scheduled"
} else := {"effect":"deny", "reason":"grant_suspended"} if {
 input.grant == "suspended"
} else := {"effect":"deny", "reason":"grant_revoked"} if {
 input.grant == "revoked"
} else := {"effect":"deny", "reason":"request_denied"} if {
 input.grant == "denied"
} else := {"effect":"allow", "reason":"grant_active"} if {
 input.grant == "active"
} else := {"effect":"action_required", "reason":"request_pending"} if {
 input.action in status_actions
 input.grant == "pending"
} else := {"effect":"action_required", "reason":"request_access"} if {
 input.action in status_actions
 input.grant == "unconnected"
} else := {"effect":"deny", "reason":"grant_required"}
