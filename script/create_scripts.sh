#!/bin/bash

# AgentSmith-HUB Script Generator
# This script creates deployment scripts for the AgentSmith-HUB package

set -e

# Check if target directory is provided
if [ $# -lt 1 ] || [ $# -gt 2 ]; then
    echo "Usage: $0 <target_directory> [architecture]"
    echo "This script creates start.sh and stop.sh in the target directory"
    echo "Architecture: amd64 (default) or arm64"
    exit 1
fi

TARGET_DIR="$1"
ARCHITECTURE="${2:-amd64}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Validate architecture
if [ "$ARCHITECTURE" != "amd64" ] && [ "$ARCHITECTURE" != "arm64" ]; then
    echo "Error: Architecture must be 'amd64' or 'arm64'"
    exit 1
fi

# Colors for output
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

print_info() {
    echo -e "${GREEN}[INFO]${NC} $1"
}

print_warn() {
    echo -e "${YELLOW}[WARN]${NC} $1"
}

# Ensure target directory exists
mkdir -p "$TARGET_DIR"

print_info "Creating deployment scripts in $TARGET_DIR"
print_info "Target architecture: $ARCHITECTURE"

# Create start.sh (based on run.sh)
if [ -f "$SCRIPT_DIR/run.sh" ]; then
    print_info "Creating start.sh..."
    cp "$SCRIPT_DIR/run.sh" "$TARGET_DIR/start.sh"
    chmod +x "$TARGET_DIR/start.sh"
else
    print_warn "Source run.sh not found, creating basic start.sh..."
    cat > "$TARGET_DIR/start.sh" << 'EOF'
#!/bin/bash

# AgentSmith-HUB Start Script

set -e

# Get script directory
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# Configuration
BINARY_NAME="agentsmith-hub"
CONFIG_ROOT="config"

# Colors for output
GREEN='\033[0;32m'
RED='\033[0;31m'
NC='\033[0m'

print_info() {
    echo -e "${GREEN}[INFO]${NC} $1"
}

print_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

# Check if binary exists
if [ ! -f "$BINARY_NAME" ]; then
    print_error "Binary $BINARY_NAME not found!"
    exit 1
fi

# Set library path if lib directory exists
if [ -d "lib" ]; then
    export LD_LIBRARY_PATH="$(pwd)/lib:${LD_LIBRARY_PATH}"
    print_info "Set library path: $(pwd)/lib"
fi

# Check config directory
if [ ! -d "$CONFIG_ROOT" ]; then
    print_error "Config directory $CONFIG_ROOT not found!"
    exit 1
fi

# Make binary executable
chmod +x "$BINARY_NAME"

print_info "Starting AgentSmith-HUB..."
print_info "Web interface will be available at: http://localhost:8080"
print_info "Press Ctrl+C to stop"

# Start the application
if [ "$1" = "--follower" ]; then
    print_info "Starting AgentSmith-HUB in follower mode..."
    if [ -n "$LEADER_ADDR" ]; then
        exec "./$BINARY_NAME" -config_root "$CONFIG_ROOT" --follower "$LEADER_ADDR"
    else
        print_error "LEADER_ADDR environment variable is required for follower mode"
        exit 1
    fi
else
    print_info "Starting AgentSmith-HUB in leader mode..."
    exec "./$BINARY_NAME" -config_root "$CONFIG_ROOT"
fi
EOF
    chmod +x "$TARGET_DIR/start.sh"
fi

# Create stop.sh
if [ -f "$SCRIPT_DIR/stop.sh" ]; then
    print_info "Creating stop.sh..."
    cp "$SCRIPT_DIR/stop.sh" "$TARGET_DIR/stop.sh"
    chmod +x "$TARGET_DIR/stop.sh"
else
    print_warn "Source stop.sh not found, creating basic stop.sh..."
    cat > "$TARGET_DIR/stop.sh" << 'EOF'
#!/bin/bash

# AgentSmith-HUB Stop Script

# Colors for output
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
NC='\033[0m'

print_info() {
    echo -e "${GREEN}[INFO]${NC} $1"
}

print_warn() {
    echo -e "${YELLOW}[WARN]${NC} $1"
}

print_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

print_info "Stopping AgentSmith-HUB..."

# Find and stop all agentsmith-hub processes
PIDS=$(pgrep -f "agentsmith-hub" 2>/dev/null || true)

if [ -z "$PIDS" ]; then
    print_info "No running AgentSmith-HUB processes found."
    exit 0
fi

print_info "Found running processes: $PIDS"

# Try graceful shutdown first
print_info "Sending TERM signal..."
echo "$PIDS" | xargs kill -TERM 2>/dev/null || true

# Wait a bit for graceful shutdown
sleep 3

# Check if processes are still running
REMAINING=$(pgrep -f "agentsmith-hub" 2>/dev/null || true)
if [ -n "$REMAINING" ]; then
    print_warn "Some processes still running, force killing..."
    echo "$REMAINING" | xargs kill -KILL 2>/dev/null || true
    sleep 1
fi

# Final check
FINAL_CHECK=$(pgrep -f "agentsmith-hub" 2>/dev/null || true)
if [ -z "$FINAL_CHECK" ]; then
    print_info "AgentSmith-HUB stopped successfully."
else
    print_error "Failed to stop some processes."
    exit 1
fi
EOF
    chmod +x "$TARGET_DIR/stop.sh"
fi

# Create README for deployment
print_info "Creating deployment README..."
{
    printf '# AgentSmith-HUB for Linux %s\n\n' "$ARCHITECTURE"
    cat <<'EOF'
Configure Redis in `config/config.yaml`. Start the leader with `./start.sh`.
Use `./start.sh --follower` on each follower with the same Redis settings.
Keep each node in its own installation directory. Use `./stop.sh` to stop it.

The API listens on port 8080 by default. Serve `web/` and proxy `/api/` to
the API using the supplied Nginx configuration. Set `AGENTSMITH_TOKEN` on
the leader or use the generated token.

To upgrade, open **Overview** on the leader and click the version indicator.
Review the release and selected nodes before confirming. Follow progress in
**Operations History → HUB Upgrade** or in the leader's `logs/upgrades.jsonl`.

https://github.com/EBWi11/AgentSmith-HUB
EOF
} > "$TARGET_DIR/README.md"

print_info "Deployment scripts created successfully!"
print_info "Target architecture: $ARCHITECTURE"
print_info "Created files:"
print_info "  - $TARGET_DIR/start.sh (with architecture detection)"
print_info "  - $TARGET_DIR/stop.sh"
print_info "  - $TARGET_DIR/README.md (architecture-specific)"
