import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, waitFor, fireEvent } from "@testing-library/react";
import { MemoryRouter, Routes, Route } from "react-router-dom";
import { AuthProvider } from "../context/AuthContext";
import { Register } from "../pages/Register";
import { Login } from "../pages/Login";
import { api, ApiError } from "../api";
import type { AuthUser } from "../types";

vi.mock("../api", () => {
  class MockApiError extends Error {
    status: number;
    constructor(status: number, message: string) {
      super(message);
      this.status = status;
      this.name = "ApiError";
    }
  }

  return {
    ApiError: MockApiError,
    api: {
      getFacilities: vi.fn().mockResolvedValue([]),
      register: vi.fn(),
      login: vi.fn(),
      me: vi.fn(),
      logout: vi.fn(),
    },
  };
});

describe("Frontend Registration Flow", () => {
  const newStudent: AuthUser = {
    id: "usr-new-1",
    email: "ayesha@example.test",
    displayName: "Ayesha Khan",
    roles: ["student"],
  };

  const renderRegister = () =>
    render(
      <MemoryRouter initialEntries={["/register"]}>
        <AuthProvider>
          <Routes>
            <Route path="/" element={<div>Home Page Content</div>} />
            <Route path="/register" element={<Register />} />
            <Route path="/login" element={<Login />} />
          </Routes>
        </AuthProvider>
      </MemoryRouter>
    );

  const fillForm = (overrides: Partial<Record<"name" | "email" | "password" | "confirm", string>> = {}) => {
    fireEvent.change(screen.getByLabelText("Full name"), {
      target: { value: overrides.name ?? "  Ayesha Khan  " },
    });
    fireEvent.change(screen.getByLabelText("Email address"), {
      target: { value: overrides.email ?? "  ayesha@example.test  " },
    });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: overrides.password ?? "  secret pass 1  " },
    });
    fireEvent.change(screen.getByLabelText("Confirm password"), {
      target: { value: overrides.confirm ?? overrides.password ?? "  secret pass 1  " },
    });
  };

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(api.me).mockRejectedValue(new ApiError(401, "unauthorized"));
  });

  it("shows friendly errors for an empty form and does not call the API", async () => {
    renderRegister();

    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));

    expect(screen.getByText("Please enter your full name")).toBeInTheDocument();
    expect(screen.getByText("Email address is required")).toBeInTheDocument();
    expect(screen.getByText("Password is required")).toBeInTheDocument();
    expect(screen.getByText("Please type your password again")).toBeInTheDocument();
    expect(api.register).not.toHaveBeenCalled();
  });

  it("rejects short passwords and mismatched confirmation", async () => {
    renderRegister();

    fillForm({ password: "short", confirm: "short" });
    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));
    expect(screen.getByText("Password must be at least 8 characters")).toBeInTheDocument();

    fillForm({ password: "longenough1", confirm: "different1" });
    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));
    expect(screen.getByText("Passwords do not match")).toBeInTheDocument();
    expect(api.register).not.toHaveBeenCalled();
  });

  it("registers with trimmed name and email, keeps password exact, signs in and goes home", async () => {
    vi.mocked(api.register).mockResolvedValueOnce(newStudent);
    vi.mocked(api.login).mockResolvedValueOnce(newStudent);

    renderRegister();
    fillForm();
    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));

    await waitFor(() => {
      expect(api.register).toHaveBeenCalledWith({
        email: "ayesha@example.test",
        displayName: "Ayesha Khan",
        password: "  secret pass 1  ",
      });
      expect(api.login).toHaveBeenCalledWith({
        email: "ayesha@example.test",
        password: "  secret pass 1  ",
      });
      expect(screen.getByText("Home Page Content")).toBeInTheDocument();
    });
  });

  it("explains when the email is already registered", async () => {
    vi.mocked(api.register).mockRejectedValueOnce(
      new ApiError(409, "an account with this email address already exists")
    );

    renderRegister();
    fillForm();
    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));

    await waitFor(() => {
      expect(
        screen.getByText(/An account with this email address already exists\. Please sign in instead\./)
      ).toBeInTheDocument();
    });
    expect(api.login).not.toHaveBeenCalled();
  });

  it("shows the server's validation message with a capital letter", async () => {
    vi.mocked(api.register).mockRejectedValueOnce(
      new ApiError(400, "please enter a valid email address")
    );

    renderRegister();
    fillForm();
    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));

    await waitFor(() => {
      expect(screen.getByText("Please enter a valid email address")).toBeInTheDocument();
    });
  });

  it("tells the user to sign in manually if automatic sign-in fails after creating the account", async () => {
    vi.mocked(api.register).mockResolvedValueOnce(newStudent);
    vi.mocked(api.login).mockRejectedValueOnce(new ApiError(503, "busy"));

    renderRegister();
    fillForm();
    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));

    await waitFor(() => {
      expect(screen.getByText("Your account has been created")).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Go to Sign In" })).toBeInTheDocument();
    });
  });

  it("disables the button and shows progress while the request is in flight", async () => {
    let resolveRegister: (user: AuthUser) => void = () => {};
    vi.mocked(api.register).mockReturnValueOnce(
      new Promise<AuthUser>((resolve) => {
        resolveRegister = resolve;
      })
    );
    vi.mocked(api.login).mockResolvedValueOnce(newStudent);

    renderRegister();
    fillForm();
    fireEvent.click(screen.getByRole("button", { name: "Create Account" }));

    const pending = await screen.findByRole("button", { name: "Creating account..." });
    expect(pending).toBeDisabled();

    resolveRegister(newStudent);
    await waitFor(() => {
      expect(api.register).toHaveBeenCalledTimes(1);
    });
  });

  it("links between the sign-in and create-account pages", async () => {
    render(
      <MemoryRouter initialEntries={["/login"]}>
        <AuthProvider>
          <Routes>
            <Route path="/login" element={<Login />} />
            <Route path="/register" element={<Register />} />
          </Routes>
        </AuthProvider>
      </MemoryRouter>
    );

    fireEvent.click(screen.getByRole("link", { name: "Create an account" }));

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Create Account" })).toBeInTheDocument();
    });
    expect(screen.getByRole("link", { name: "Sign in" })).toBeInTheDocument();
  });
});
