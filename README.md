# ⚡ GIKI Sports Complex — Web Application

Official sports facility booking, timings directory, digital wallet, gym membership passes, and Director of Sports administration portal for the **Ghulam Ishaq Khan Institute of Engineering Sciences and Technology (GIKI)**.

---

## 🌟 Overview

The **GIKI Sports Complex Portal** provides students, faculty, and administrative staff with a modern, high-performance platform for campus sports administration:

1. **Facilities & Live Operational Status**: Comprehensive directory of all 9 sports facilities with Google Maps-style live operating indicators (`Open now`, `Closing soon`, `Closed`, `Reserved`, `Maintenance`), audience-tailored schedules (`student`, `faculty`, `women_only`, `staff`, `general`), and Director management modals with custom time pickers.
2. **Padel Court Slot Booking Engine**: Concurrency-safe slot reservation with 5-minute atomic holds, automated background hold release worker, and digital wallet checkout.
3. **Gym Membership Pass**: Dynamic membership management where the Sports Director can configure the pass title, fee, validity duration in calendar days, and facility perks. Instant activation and zero-penalty continuous renewals via GIKI Wallet.
4. **Campus Digital Wallet**: Double-entry bookkeeping ledger tracking top-ups, court reservations, and gym pass purchases.
5. **Director of Sports Showcase & Notices**: Dedicated portal for official tournament victories, HEC Intervarsity trophies, announcements, and image uploads.
6. **Robust Session Security**: Argon2id password hashing, HttpOnly session cookies (`__Host-giki_session`), role-based access control (RBAC), and anti-CSRF Origin verification.

---

## 🚀 Technology Stack

### Backend
- **Language & Runtime**: [Go 1.24+](https://go.dev/)
- **Web Framework**: [Go Fiber v2](https://gofiber.io/) — sub-millisecond responses powered by `fasthttp`.
- **Database**: [PostgreSQL 16+](https://www.postgresql.org/) using [pgx/v5](https://github.com/jackc/pgx) high-performance connection pool.
- **Database Migrations**: [Goose](https://github.com/pressly/goose) migration runner (`backend/cmd/migrate`) applying 13 incremental schema revisions in `giki_sports`.
- **Security & Cryptography**: [Argon2id](https://pkg.go.dev/golang.org/x/crypto/argon2) password hashing with precomputed dummy hash resistance, secure session repository, and role middleware (`student`, `faculty`, `sports_director`, `super_admin`).
- **Ledger Integrity**: Strict double-entry accounting ledger with balance invariants for all wallet transactions.

### Frontend
- **Framework**: [React 19](https://react.dev/) + [TypeScript](https://www.typescriptlang.org/)
- **Bundler & Tooling**: [Vite](https://vite.dev/) with configured `/api` proxy.
- **Styling**: [Tailwind CSS v4](https://tailwindcss.com/) with `@tailwindcss/vite` Oxide engine.
- **Icons**: [Lucide React](https://lucide.dev/)
- **Testing**: [Vitest](https://vitest.dev/) + Testing Library with comprehensive component, modal, and route coverage.

---

## 📁 Repository Structure

```text
giki sports complex/
├── README.md                               # Project documentation & API guide
├── backend/
│   ├── cmd/
│   │   ├── migrate/                        # Goose database migration runner
│   │   ├── fund-dev-wallet/                # Development wallet funding CLI
│   │   ├── provision-dev-user/             # Development user provisioning tool
│   │   └── seed/                           # Initial campus facilities seed script
│   ├── migrations/                         # 13 SQL migrations (schema, tables, indices)
│   ├── internal/
│   │   ├── authentication/                 # Argon2id auth, sessions, and route middleware
│   │   ├── config/                         # Environment configuration loader
│   │   ├── content/                        # Announcements, achievements & image uploads
│   │   ├── database/                       # PostgreSQL pgx connection pool setup
│   │   ├── facility/                       # Facilities, schedules, live status & modals
│   │   ├── membership/                     # Gym membership plans, validity, and passes
│   │   ├── padel/                          # Padel booking engine, holds & cleaner worker
│   │   ├── session/                        # Session storage & token repository
│   │   ├── user/                           # User repository & RBAC roles
│   │   └── wallet/                         # Double-entry ledger & balance management
│   ├── uploads/                            # Stored image uploads for announcements/achievements
│   ├── go.mod                              # Go module definition
│   ├── go.sum                              # Dependency checksums
│   └── main.go                             # Application bootstrap & route assembly
└── frontend/
    ├── package.json                        # React, Vite, Tailwind v4, Lucide dependencies
    ├── vite.config.ts                      # Vite configuration with backend proxy
    ├── index.html                          # Entry HTML
    └── src/
        ├── api.ts                          # Typed REST API client for backend
        ├── types.ts                        # TypeScript interfaces & validation contracts
        ├── components/
        │   ├── CreateFacilityModal.tsx     # Director facility creation modal
        │   ├── EditFacilityModal.tsx       # Director facility edit modal (status, notes)
        │   ├── TimePicker.tsx              # Custom interactive 24h time slot picker
        │   ├── FacilitiesGrid.tsx          # Facilities listing with audience filters
        │   ├── FacilityCard.tsx            # Card component with live Google Maps status
        │   ├── Navbar.tsx                  # Header navigation & user session state
        │   └── Footer.tsx                  # Institutional footer
        ├── pages/
        │   ├── Home.tsx                    # Landing hero, facilities, announcements, achievements
        │   ├── FacilityDetail.tsx          # Facility view with weekly schedules & management
        │   ├── Membership.tsx              # Decluttered gym pass & Director plan editor
        │   ├── PadelBooking.tsx            # Interactive padel court slot reservation
        │   └── Wallet.tsx                  # Digital wallet balance & transaction ledger
        └── test/                           # Vitest component & integration test suites
```

---

## ⚡ Getting Started

### Prerequisites
- **Go**: 1.24 or higher
- **Node.js**: 20 or higher (`npm` included)
- **PostgreSQL**: 16 or higher running locally or in Docker

---

### 1. Database Setup & Migrations

Ensure your PostgreSQL service is running, create the database (e.g. `giki_sports`), and configure your `.env` file in `backend/`:

```env
# backend/.env
DB_HOST=localhost
DB_PORT=5434
DB_NAME=giki_sports
DB_USER=giki_user
DB_PASSWORD=your_password
DB_SSLMODE=disable
PORT=8081
TRUSTED_ORIGINS=http://localhost:5173,http://localhost:3000
```

Run database migrations to apply all 13 schema revisions:

```powershell
cd backend
go run ./cmd/migrate up
```

*(Optional) Check migration status:*
```powershell
go run ./cmd/migrate status
```

---

### 2. Provision Local Development Accounts (No Pre-shared Passwords Needed)

User accounts are intentionally not hardcoded into migrations. Each developer generates their own local accounts and sets their own passwords interactively using the built-in CLI:

**Provision a Sports Director Account:**
```powershell
cd backend
go run ./cmd/provision-dev-user --dev --preset director
```
*Prompts interactively for any password you choose, creating `director@example.test` with the `sports_director` administrative role.*

**Provision a Student Account & Fund Test Wallet:**
```powershell
cd backend
go run ./cmd/provision-dev-user --dev --preset student
go run ./cmd/fund-dev-wallet --dev --preset student
```
*Creates `student@example.test` with the `student` role and adds test funds to their digital wallet for testing court slot bookings and gym passes.*

---

### 3. Run the Go Backend

```powershell
cd backend
go run .
```

The Go server will start on:
👉 **`http://localhost:8081`**

Verify backend health:
```powershell
curl http://localhost:8081/api/health
curl http://localhost:8081/api/ready
```

---

### 4. Run the React Frontend

Open a new terminal window, install dependencies, and start Vite:

```powershell
cd frontend
npm install
npm run dev
```

The application will launch on:
👉 **`http://localhost:5173`** (with automatic `/api` proxy to the Go backend).

---

## 📡 REST API Reference

### 🟢 System & Health
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/health` | Application process liveness check (`Go Fiber v2 / fasthttp`). |
| `GET` | `/api/ready` | Verifies live PostgreSQL connection pool readiness. |

---

### 🔐 Authentication & Session
| Method | Endpoint | Description |
|---|---|---|
| `POST` | `/api/auth/register` | Register a new user account with role assignment. |
| `POST` | `/api/auth/login` | Authenticate user via Argon2id verification; sets HttpOnly session cookie. |
| `GET` | `/api/auth/me` | Retrieve the authenticated user profile and roles. |
| `POST` | `/api/auth/logout` | Invalidate current session and clear session cookie. |

---

### 🏸 Facilities & Schedules
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/facilities` | List all sports facilities with live status and weekly schedules. |
| `GET` | `/api/facilities/:slug` | Retrieve single facility details by slug. |
| `POST` | `/api/facilities` | **Director / Super Admin**: Create a new facility with custom slug. |
| `PATCH` | `/api/facilities/:slug` | **Director / Super Admin**: Update facility name, status (`ACTIVE`, `RESERVED`, `MAINTENANCE`, `CLOSED`), "until" timestamps, and notes. |
| `POST` | `/api/facilities/:slug/schedules` | **Director / Super Admin**: Add weekly operating window with audience tag. |
| `PUT` | `/api/facilities/:slug/schedules/:id` | **Director / Super Admin**: Update an operating schedule window. |
| `DELETE` | `/api/facilities/:slug/schedules/:id` | **Director / Super Admin**: Remove an operating schedule window. |

---

### 🎾 Padel Court Booking Engine
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/padel/facilities` | List courts configured for padel bookings. |
| `GET` | `/api/padel/slots` | Fetch court slot availability for a specified date (`?facilityId=...&date=YYYY-MM-DD`). |
| `POST` | `/api/padel/slots/:id/hold` | Place an atomic 5-minute hold on an available slot. |
| `POST` | `/api/padel/bookings` | Confirm booking using held slot and debit user wallet balance. |
| `GET` | `/api/padel/bookings/me` | Retrieve personal padel court booking history. |

*Note: A background cleaner worker automatically runs every 30 seconds to release unconfirmed holds past their 5-minute window.*

---

### 🏋️ Gym Membership Pass
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/memberships/plan` | Fetch current active gym membership plan details. |
| `PATCH` | `/api/memberships/plan` | **Director / Super Admin**: Update plan title/name, validity duration in days, fee in paisa, and perks description. |
| `GET` | `/api/memberships/me` | Retrieve user active pass status, countdown days remaining, and purchase history. |
| `POST` | `/api/memberships/purchase` | Purchase or continuously renew a gym membership pass via wallet debit (idempotent). |
| `GET` | `/api/admin/memberships` | **Director / Super Admin**: Audit all active and historical gym memberships across the campus. |

---

### 💳 Digital Wallet & Ledger
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/wallet/me` | Retrieve current authenticated user wallet balance and transaction ledger. |

---

### 📢 Announcements, Achievements & Media
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/content/announcements` | List published campus sports notices and alerts. |
| `GET` | `/api/content/achievements` | List published tournament victories and trophies. |
| `POST` | `/api/content/items` | **Director / Super Admin**: Create draft or publish announcement/achievement. |
| `PUT` | `/api/content/items/:id` | **Director / Super Admin**: Update announcement or achievement. |
| `DELETE` | `/api/content/items/:id` | **Director / Super Admin**: Delete content item. |
| `POST` | `/api/content/upload` | **Director / Super Admin**: Upload announcement banner or trophy image. |

---

## 🏛️ Campus Facilities

1. **Padel (Court 1 & 2)**: Panoramic tempered glass, tournament turf, 800 Lux LED lighting.
2. **Badminton**: 4 BWF-certified teakwood sprung courts with climate cooling.
3. **Squash (Courts 1-3)**: Junckers beech flooring and electronic score monitors.
4. **Tennis (Courts 1 & 2)**: US Open-grade acrylic cushioned hard courts.
5. **Futsal**: FIFA Quality artificial turf with rebound netting.
6. **Table Tennis**: 6 ITTF-approved Butterfly tournament tables.
7. **Gymnasium**: Divided into New Gym (paid pass) and Old Gym (free student access).
8. **Swimming Pool**: 25-meter 6-lane temperature-controlled pool with ozone filtration.

---

## 🧪 Testing & Quality Assurance

### Frontend Testing
Run unit and integration tests using Vitest:

```powershell
cd frontend
npm test
```

Run TypeScript compilation and production build:

```powershell
cd frontend
npm run build
```

### Backend Testing
Run all Go unit and integration tests:

```powershell
cd backend
go test -v ./internal/...
```

---

## 📄 License & Institutional Context

Developed for the **Ghulam Ishaq Khan Institute of Engineering Sciences and Technology (GIKI)** Sports Complex Department. All rights reserved.
