#!/bin/bash

# AgentSmith-HUB Run Script
# This script starts the AgentSmith-HUB services

set -e

# Get script directory
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# Configuration
CONFIG_ROOT="/opt/hub_config"
BINARY_NAME="agentsmith-hub"
BUILD_DIR="build"
DIST_DIR="dist"

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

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

# Function to check if binary exists in different locations
find_binary() {
    # Check dist directory first (production build)
    if [ -f "$DIST_DIR/$BINARY_NAME" ]; then
        echo "$DIST_DIR/$BINARY_NAME"
        return 0
    fi
    
    # Check build directory (development build)
    if [ -f "$BUILD_DIR/$BINARY_NAME" ]; then
        echo "$BUILD_DIR/$BINARY_NAME"
        return 0
    fi
    
    # Check current directory
    if [ -f "$BINARY_NAME" ]; then
        echo "$BINARY_NAME"
        return 0
    fi
    
    return 1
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
            print_warn "Unknown architecture: $arch, defaulting to amd64"
            echo "amd64"
            ;;
    esac
}

# Function to set library path with architecture detection
setup_library_path() {
    local binary_dir="$(dirname "$1")"
    local system_arch=$(detect_architecture)
    
    # Check for lib directory relative to binary (preferred)
    if [ -d "$binary_dir/lib" ]; then
        export LD_LIBRARY_PATH="$binary_dir/lib:${LD_LIBRARY_PATH}"
        print_info "Using library path: $binary_dir/lib"
    # Check for architecture-specific lib directory in project root
    elif [ -d "lib/linux/$system_arch" ]; then
        export LD_LIBRARY_PATH="$(pwd)/lib/linux/$system_arch:${LD_LIBRARY_PATH}"
        print_info "Using library path: $(pwd)/lib/linux/$system_arch (detected architecture: $system_arch)"
    # Fallback to generic linux lib directory
    elif [ -d "lib/linux" ]; then
        export LD_LIBRARY_PATH="$(pwd)/lib/linux:${LD_LIBRARY_PATH}"
        print_info "Using library path: $(pwd)/lib/linux (fallback)"
    else
        print_warn "No lib directory found, continuing without setting LD_LIBRARY_PATH"
        print_warn "Expected locations:"
        print_warn "  - $binary_dir/lib (preferred)"
        print_warn "  - $(pwd)/lib/linux/$system_arch (architecture-specific)"
        print_warn "  - $(pwd)/lib/linux (fallback)"
    fi
}

# Use one shutdown path for manual stops and restarts.
stop_current_installation() {
    HUB_STOP_DIR="$(dirname "$BINARY_PATH")" bash "$SCRIPT_DIR/stop.sh" "$@"
}

# Function to check config directory
check_config() {
    local binary_dir="$(dirname "$1")"
    
    # Check for absolute config path first (preferred)
    if [ -d "$CONFIG_ROOT" ]; then
        print_info "Using config directory: $CONFIG_ROOT"
    else
        # CONFIG_ROOT doesn't exist, try to create it from available config
        print_info "Preferred config directory not found: $CONFIG_ROOT"
        
        # Check if we have config in binary directory
        if [ -d "$binary_dir/config" ]; then
            print_info "Found config in binary directory: $binary_dir/config"
            print_info "Copying config to preferred location: $CONFIG_ROOT"
            
            # Create the directory
            if sudo mkdir -p "$CONFIG_ROOT" 2>/dev/null; then
                print_info "Created directory: $CONFIG_ROOT"
            else
                print_warn "Failed to create directory with sudo, trying without sudo..."
                if mkdir -p "$CONFIG_ROOT" 2>/dev/null; then
                    print_info "Created directory: $CONFIG_ROOT"
                else
                    print_error "Failed to create directory: $CONFIG_ROOT"
                    print_error "Please run: sudo mkdir -p $CONFIG_ROOT"
                    exit 1
                fi
            fi
            
            # Copy config files
            if sudo cp -r "$binary_dir/config"/* "$CONFIG_ROOT/" 2>/dev/null; then
                print_info "Successfully copied config files to: $CONFIG_ROOT"
                # Set proper ownership
                if sudo chown -R $(whoami):$(whoami) "$CONFIG_ROOT" 2>/dev/null; then
                    print_info "Set proper ownership for config directory"
                else
                    print_warn "Failed to set ownership, but config files are copied"
                fi
            else
                print_warn "Failed to copy with sudo, trying without sudo..."
                if cp -r "$binary_dir/config"/* "$CONFIG_ROOT/" 2>/dev/null; then
                    print_info "Successfully copied config files to: $CONFIG_ROOT"
                else
                    print_error "Failed to copy config files to: $CONFIG_ROOT"
                    print_error "Please check permissions and try again"
                    exit 1
                fi
            fi
            
        # Check for config directory in current working directory (backward compatibility)
        elif [ -d "config" ]; then
            print_info "Found config in current directory: $(pwd)/config"
            print_info "Copying config to preferred location: $CONFIG_ROOT"
            
            # Create the directory
            if sudo mkdir -p "$CONFIG_ROOT" 2>/dev/null; then
                print_info "Created directory: $CONFIG_ROOT"
            else
                print_warn "Failed to create directory with sudo, trying without sudo..."
                if mkdir -p "$CONFIG_ROOT" 2>/dev/null; then
                    print_info "Created directory: $CONFIG_ROOT"
                else
                    print_error "Failed to create directory: $CONFIG_ROOT"
                    print_error "Please run: sudo mkdir -p $CONFIG_ROOT"
                    exit 1
                fi
            fi
            
            # Copy config files
            if sudo cp -r "config"/* "$CONFIG_ROOT/" 2>/dev/null; then
                print_info "Successfully copied config files to: $CONFIG_ROOT"
                # Set proper ownership
                if sudo chown -R $(whoami):$(whoami) "$CONFIG_ROOT" 2>/dev/null; then
                    print_info "Set proper ownership for config directory"
                else
                    print_warn "Failed to set ownership, but config files are copied"
                fi
            else
                print_warn "Failed to copy with sudo, trying without sudo..."
                if cp -r "config"/* "$CONFIG_ROOT/" 2>/dev/null; then
                    print_info "Successfully copied config files to: $CONFIG_ROOT"
                else
                    print_error "Failed to copy config files to: $CONFIG_ROOT"
                    print_error "Please check permissions and try again"
                    exit 1
                fi
            fi
            
        else
            print_error "No config directory found!"
            print_error "Please ensure the config directory is present with proper configuration files."
            echo ""
            echo "Expected locations (in order of preference):"
            echo "  - $CONFIG_ROOT (preferred)"
            echo "  - $binary_dir/config (relative to binary)"
            echo "  - $(pwd)/config (current directory)"
            echo ""
            echo "To create the default config directory:"
            echo "  sudo mkdir -p $CONFIG_ROOT"
            echo "  sudo chown \$(whoami):\$(whoami) $CONFIG_ROOT"
            exit 1
        fi
    fi
}

# Main function
main() {
    print_info "Starting AgentSmith-HUB..."
    # Enable GreenTea GC if not explicitly set
    export GOEXPERIMENT=${GOEXPERIMENT:-greenteagc}
    
    # Find binary
    BINARY_PATH=$(find_binary)
    if [ $? -ne 0 ]; then
        print_error "AgentSmith-HUB binary not found!"
        echo ""
        echo "Please build the project first:"
        echo "  make all          # For production build"
        echo "  make backend      # For development build"
        echo ""
        echo "Or ensure the binary is in one of these locations:"
        echo "  - $DIST_DIR/$BINARY_NAME"
        echo "  - $BUILD_DIR/$BINARY_NAME"
        echo "  - ./$BINARY_NAME"
        exit 1
    fi
    
    print_info "Found binary: $BINARY_PATH"
    
    # Determine run mode based on command line flag
    if [ "$IS_FOLLOWER" = "true" ]; then
        print_info "Running in FOLLOWER mode"
        RUN_MODE="follower"
    else
        print_info "Running in LEADER mode (default)"
        RUN_MODE="leader"
    fi
    
    # Check and setup configuration directory (both leader and follower need config)
    check_config "$BINARY_PATH"
    
    # Setup library path
    setup_library_path "$BINARY_PATH"
    
    # Make binary executable
    chmod +x "$BINARY_PATH"
    
    # Show version information
    print_info "Version information:"
    if "$BINARY_PATH" -version 2>/dev/null; then
        echo ""
    else
        print_warn "Could not retrieve version information"
    fi
    
    # Show system architecture information
    local system_arch=$(detect_architecture)
    print_info "System architecture: $(uname -m) (mapped to: $system_arch)"
    print_info "Working directory: $SCRIPT_DIR"
    print_info "Library path: ${LD_LIBRARY_PATH:-'not set'}"
    print_info "Config root: $CONFIG_ROOT"
    echo ""
    
    # Stop existing processes if requested
    if [ "$STOP_EXISTING" = "true" ]; then
        print_info "Restart mode enabled - stopping existing processes first..."
        if [ "$FORCE_STOP" = "true" ]; then
            stop_current_installation --force
        else
            stop_current_installation --no-force
        fi
    fi

    # Calculate config path for binary
    BINARY_DIR="$(dirname "$BINARY_PATH")"
    
    # If CONFIG_ROOT is absolute, use it directly; otherwise calculate relative path
    if [[ "$CONFIG_ROOT" = /* ]]; then
        # Absolute path - use as is
        CONFIG_ARG="$CONFIG_ROOT"
    else
        # Relative path - calculate relative to binary location
        CONFIG_ARG=$(realpath --relative-to="$BINARY_DIR" "$CONFIG_ROOT")
    fi
    
    # Check for environment variable token
    if [ -n "${AGENTSMITH_TOKEN:-}" ]; then
        print_info "Using token from environment variable AGENTSMITH_TOKEN"
    else
        print_info "No AGENTSMITH_TOKEN environment variable found, will use file-based token"
    fi
    
    # Start the application based on mode
    cd "$(dirname "$BINARY_PATH")"
    
    if [ "$RUN_MODE" = "follower" ]; then
        print_info "Starting AgentSmith-HUB in FOLLOWER mode..."
        print_info "Will auto-discover cluster via Redis"
        print_info "Press Ctrl+C to stop"
        echo ""
        
        # Start as follower (no -leader flag)
        print_info "Executing: ./$BINARY_NAME -config_root $CONFIG_ARG"
        exec "./$BINARY_NAME" -config_root "$CONFIG_ARG"
    else
        print_info "Starting AgentSmith-HUB in LEADER mode..."
        print_info "Web interface will be available at: http://localhost:8080"
        print_info "Press Ctrl+C to stop"
        echo ""
        
        # Start as leader (with -leader flag)
        print_info "Executing: ./$BINARY_NAME -config_root $CONFIG_ARG -leader"
        exec "./$BINARY_NAME" -config_root "$CONFIG_ARG" -leader
    fi
}

# Parse command line arguments
IS_FOLLOWER="false"
STOP_EXISTING="false"
FORCE_STOP="false"
while [[ $# -gt 0 ]]; do
    case $1 in
        --help|-h)
            echo "AgentSmith-HUB Run Script"
            echo ""
            echo "Usage: $0 [OPTIONS]"
            echo ""
            echo "Options:"
            echo "  --help, -h           Show this help message"
            echo "  --version, -v        Show version information and exit"
            echo "  --check, -c          Check dependencies and configuration"
            echo "  --follower           Run as follower node (auto-discovers cluster via Redis)"
            echo "  --restart            Stop existing processes before starting (graceful shutdown)"
            echo "  --force-restart      Force stop existing processes before starting"
            echo ""
            echo "Default Mode: Leader (starts with web interface on port 8080)"
            echo "Follower Mode: Connects to existing cluster via Redis configuration"
            echo ""
            echo "Process Management:"
            echo "  --restart            Check for running processes and stop them gracefully before starting"
            echo "  --force-restart      Force kill any running processes before starting"
            echo ""
            echo "This script automatically detects the binary location and configuration."
            echo "It will look for the binary in the following order:"
            echo "  1. $DIST_DIR/$BINARY_NAME (production build)"
            echo "  2. $BUILD_DIR/$BINARY_NAME (development build)"
            echo "  3. ./$BINARY_NAME (current directory)"
            echo ""
            echo "Configuration directory search order:"
            echo "  1. /opt/hub_config (preferred system location)"
            echo "  2. <binary_dir>/config (relative to binary)"
            echo "  3. ./config (current directory)"
            echo ""
            echo "Library path search order:"
            echo "  1. <binary_dir>/lib (preferred - architecture-specific libraries)"
            echo "  2. ./lib/linux/<arch> (architecture-specific: amd64/arm64)"
            echo "  3. ./lib/linux (fallback)"
            echo ""
            echo "Architecture Detection:"
            echo "  - Current system: $(uname -m)"
            echo "  - Mapped to: $(detect_architecture)"
            echo ""
            echo "Examples:"
            echo "  $0                    # Start as leader (default)"
            echo "  $0 --follower         # Start as follower"
            echo "  $0 --restart          # Stop existing processes and restart as leader"
            echo "  $0 --force-restart    # Force stop existing processes and restart as leader"
            echo "  $0 --follower --restart # Stop existing processes and restart as follower"
            echo ""
            echo "Note: Both leader and follower nodes need the same Redis configuration"
            echo "      in their config.yaml file to join the same cluster."
            echo ""
            exit 0
            ;;
        --follower)
            IS_FOLLOWER="true"
            shift
            ;;
        --restart)
            STOP_EXISTING="true"
            FORCE_STOP="false"
            shift
            ;;
        --force-restart)
            STOP_EXISTING="true"
            FORCE_STOP="true"
            shift
            ;;
        --version|-v)
            BINARY_PATH=$(find_binary)
            if [ $? -eq 0 ]; then
                "$BINARY_PATH" -version
            else
                print_error "Binary not found, cannot show version"
                exit 1
            fi
            exit 0
            ;;
        --check|-c)
            print_info "Checking dependencies and configuration..."
            
            # Show system information
            system_arch=$(detect_architecture)
            print_info "System architecture: $(uname -m) (mapped to: $system_arch)"
            
            # Check binary
            BINARY_PATH=$(find_binary)
            if [ $? -eq 0 ]; then
                print_info "✓ Binary found: $BINARY_PATH"
            else
                print_error "✗ Binary not found"
            fi
            
            # Check for running processes
            stop_current_installation --check

            # Check config
            # Save original CONFIG_ROOT
            ORIGINAL_CONFIG_ROOT="$CONFIG_ROOT"
            
            # Try to find config
            if [ -d "$CONFIG_ROOT" ]; then
                print_info "✓ Config directory found: $CONFIG_ROOT"
            elif [ -d "$(dirname "${BINARY_PATH:-./}")/config" ]; then
                print_info "✓ Config directory found: $(dirname "${BINARY_PATH:-./}")/config (relative to binary)"
            elif [ -d "config" ]; then
                print_info "✓ Config directory found: $(pwd)/config (current directory)"
            else
                print_error "✗ Config directory not found"
                echo "    Expected locations:"
                echo "      - $ORIGINAL_CONFIG_ROOT (preferred)"
                echo "      - $(dirname "${BINARY_PATH:-./}")/config (relative to binary)"
                echo "      - $(pwd)/config (current directory)"
            fi
            
            # Check libraries
            setup_library_path "${BINARY_PATH:-./}"
            if [ -n "${LD_LIBRARY_PATH:-}" ]; then
                print_info "✓ Library path set: $LD_LIBRARY_PATH"
            else
                print_warn "⚠ Library path not set (may be okay for some builds)"
            fi
            
            exit 0
            ;;
        *)
            print_error "Unknown option: $1"
            echo "Use --help for usage information"
            exit 1
            ;;
    esac
done


# Run main function
main "$@"
