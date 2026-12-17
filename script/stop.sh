#!/bin/bash

# AgentSmith-HUB Stop Script
# This script stops the AgentSmith-HUB services

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# Graceful shutdown drains every running project before the process exits, so
# SIGKILL too early loses buffered data. HUB itself allows 300 seconds
# (HUB_SHUTDOWN_TIMEOUT); leave extra room for the final flush and log sync.
DEFAULT_WAIT_TIMEOUT=330
INSTALL_DIR="$(cd "${HUB_STOP_DIR:-$(dirname "${BASH_SOURCE[0]}")}" && pwd -P)" || exit 1
BINARY="$INSTALL_DIR/agentsmith-hub"

# Function to print colored output
print_info() {
    echo -e "${GREEN}[INFO]${NC} $1"
}

print_warn() {
    echo -e "${YELLOW}[WARN]${NC} $1"
}

print_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

# Function to detect system architecture
detect_architecture() {
    local arch=$(uname -m)
    case "$arch" in
        x86_64)
            echo "amd64"
            ;;
        aarch64|arm64)
            echo "arm64"
            ;;
        *)
            echo "amd64"
            ;;
    esac
}

# Function to show help
show_help() {
    echo "AgentSmith-HUB Stop Script"
    echo ""
    echo "Usage: $0 [OPTIONS]"
    echo ""
    echo "Options:"
    echo "  --help, -h         Show this help message"
    echo "  --force, -f        Force kill processes immediately"
    echo "  --check, -c        Check for running processes without stopping"
    echo "  --timeout SECONDS  Graceful wait before force killing (default ${DEFAULT_WAIT_TIMEOUT})"
    echo "  --no-force         Never force kill; report and exit non-zero if still running"
    echo ""
    echo "This script stops only this installation of AgentSmith-HUB."
    echo "HUB drains running projects before exiting; forcing it early can drop"
    echo "in-flight data, so the wait is generous by default."
    echo ""
    echo "System Information:"
    echo "  - Architecture: $(uname -m) (mapped to: $(detect_architecture))"
}

# Never match command-line substrings, other installations or newly started
# processes. Only the original PIDs still running this executable are eligible.
check_processes() {
    local pid exe
    for pid in ${original_pids}; do
        if [[ -d /proc ]]; then
            [[ /proc/$pid/exe -ef "$BINARY" ]] || continue
        else
            exe=$(ps -p "$pid" -o comm= 2>/dev/null) || continue
            [[ "$exe" -ef "$BINARY" ]] || continue
        fi
        echo "$pid"
    done
}

# Function to show process information
show_process_info() {
    local pids="$1"
    if [ -n "$pids" ]; then
        print_info "Found running AgentSmith-HUB processes:"
        echo "$pids" | while read pid; do
            if [ -n "$pid" ]; then
                ps -p "$pid" -o pid,ppid,cmd --no-headers 2>/dev/null || echo "PID $pid (process info unavailable)"
            fi
        done
    fi
}

# Function to gracefully stop processes
graceful_stop() {
    local pids="$1"
    local wait_time="${2:-$DEFAULT_WAIT_TIMEOUT}"
    if [ -z "$pids" ]; then
        return 0
    fi

    print_info "Sending TERM signal to processes..."
    echo "$pids" | xargs kill -TERM 2>/dev/null || true
    print_info "Waiting up to ${wait_time}s for graceful shutdown (draining projects)..."
    echo "         Set HUB_SHUTDOWN_TIMEOUT in the service environment to change the server-side budget."

    local elapsed=0
    while [ "$elapsed" -lt "$wait_time" ]; do
        if [[ -z "$(check_processes)" ]]; then
            print_info "All processes exited after ${elapsed}s."
            return 0
        fi
        sleep 1
        elapsed=$((elapsed + 1))
        if [ $((elapsed % 15)) -eq 0 ] && [ "$elapsed" -lt "$wait_time" ]; then
            print_info "Still shutting down... ${elapsed}s/${wait_time}s"
        fi
    done

    [[ -z "$(check_processes)" ]]
}

# Function to force kill processes
force_stop() {
    local pids="$1"
    if [ -n "$pids" ]; then
        print_warn "Force killing remaining processes (in-flight data may be lost)..."
        echo "$pids" | xargs kill -KILL 2>/dev/null || true
        sleep 1

        # Final check
        local remaining_pids=$(check_processes)
        if [ -n "$remaining_pids" ]; then
            print_error "Some processes could not be stopped:"
            show_process_info "$remaining_pids"
            return 1
        fi
    fi
    return 0
}

# Main function
main() {
    local force_mode=false
    local check_only=false
    local no_force=false
    local wait_time="${HUB_STOP_TIMEOUT:-$DEFAULT_WAIT_TIMEOUT}"

    # Parse arguments
    while [[ $# -gt 0 ]]; do
        case $1 in
            --help|-h)
                show_help
                exit 0
                ;;
            --force|-f)
                force_mode=true
                shift
                ;;
            --check|-c)
                check_only=true
                shift
                ;;
            --no-force)
                no_force=true
                shift
                ;;
            --timeout)
                if [[ -z "$2" || ! "$2" =~ ^[0-9]+$ ]]; then
                    print_error "--timeout requires a number of seconds"
                    exit 1
                fi
                wait_time="$2"
                shift 2
                ;;
            --timeout=*)
                wait_time="${1#*=}"
                if [[ ! "$wait_time" =~ ^[0-9]+$ ]]; then
                    print_error "--timeout requires a number of seconds"
                    exit 1
                fi
                shift
                ;;
            *)
                print_error "Unknown option: $1"
                echo "Use --help for usage information"
                exit 1
                ;;
        esac
    done

    if [[ ! "$wait_time" =~ ^[0-9]{1,8}$ ]] || (( 10#$wait_time == 0 )); then
        print_error "Shutdown wait must be a positive number of seconds"
        exit 1
    fi
    wait_time=$((10#$wait_time))
    if [[ "$force_mode" == true && "$no_force" == true ]]; then
        print_error "--force and --no-force cannot be used together"
        exit 1
    fi
    print_info "Checking for AgentSmith-HUB processes..."
    local original_pids
    original_pids=$(pgrep -x agentsmith-hub 2>/dev/null)
    if [[ $? -gt 1 ]]; then
        print_error "Cannot list HUB processes with pgrep"
        exit 1
    fi

    # Check for running processes
    local pids=$(check_processes)
    if [ -z "$pids" ]; then
        print_info "No running AgentSmith-HUB processes found."
        exit 0
    fi

    # Show process information
    show_process_info "$pids"

    # If check only mode, exit here
    if [ "$check_only" = true ]; then
        exit 0
    fi

    print_info "Stopping AgentSmith-HUB processes..."

    if [ "$force_mode" = true ]; then
        # Force mode: kill immediately
        if force_stop "$pids"; then
            print_info "All processes stopped successfully."
        else
            print_error "Failed to stop some processes."
            exit 1
        fi
    else
        # Normal mode: try graceful first, then force
        if graceful_stop "$pids" "$wait_time"; then
            print_info "All processes stopped gracefully."
        elif [ "$no_force" = true ]; then
            print_error "Processes are still running after ${wait_time}s; not force killing (--no-force)."
            show_process_info "$(check_processes)"
            exit 1
        else
            print_warn "Graceful shutdown did not finish within ${wait_time}s, attempting force stop..."
            local remaining_pids=$(check_processes)
            if force_stop "$remaining_pids"; then
                print_info "All processes stopped successfully."
            else
                print_error "Failed to stop some processes."
                exit 1
            fi
        fi
    fi

    print_info "AgentSmith-HUB stopped."
}

# Run main function with all arguments
main "$@"
