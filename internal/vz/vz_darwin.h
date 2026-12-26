#ifndef VZ_DARWIN_H
#define VZ_DARWIN_H

#include <stdint.h>

typedef struct {
    void *handle;
    char *error;
} vz_result;

// --- Linux VM (relay) ---

// Creates the relay's Linux VM from the given kernel, initramfs and command
// line. Its devices are fixed: a virtio NIC on link_fd, the relay's end of the
// build's socket pair, then one on the NAT, in the order the guest names them
// eth0 and eth1; a virtio console written to console_fd; and a virtio entropy
// device. Both descriptors stay the caller's, open until the VM has stopped.
// Returns a VM handle on success.
vz_result vz_create_linux_vm(
    int cpus,
    uint64_t memory_bytes,
    const char *kernel_path,
    const char *initrd_path,
    const char *cmdline,
    int link_fd,
    int console_fd
);

// --- macOS VM (build) ---

// Creates and starts a macOS VM from a restored disk image.
// Requires hardware model + machine identifier + auxiliary storage
// (all produced during IPSW restore).
vz_result vz_create_macos_vm(
    int cpus,
    uint64_t memory_bytes,
    const char *disk_image_path,
    const char *aux_storage_path,
    const char *hardware_model_path,
    const char *machine_id_path,
    const char *shared_dir_path,
    const char *shared_dir_tag,
    int file_handle_socket_fd,
    int attach_nat              // non-zero to attach NAT device
);

// --- VM lifecycle ---

char *vz_start_vm(void *vm_handle);
char *vz_stop_vm(void *vm_handle);
// Blocks until a started VM has stopped, on its own or by vz_stop_vm: NULL
// when it powered off or was stopped, else the framework's error (caller frees).
char *vz_wait_vm(void *vm_handle);
int vz_vm_state(void *vm_handle);

// The most a VM can have on this Mac (VZVirtualMachineConfiguration's
// maximumAllowedCPUCount and maximumAllowedMemorySize, in bytes).
uint64_t vz_max_cpus(void);
uint64_t vz_max_memory(void);

// VM states (mirrors VZVirtualMachine.State)
#define VZ_STATE_STOPPED  0
#define VZ_STATE_RUNNING  1
#define VZ_STATE_PAUSED   2
#define VZ_STATE_ERROR    3
#define VZ_STATE_STARTING 4
#define VZ_STATE_STOPPING 5

// --- IPSW Restore ---

// Fetches the latest supported IPSW restore image URL from Apple.
// Returns the URL string (caller must free).
vz_result vz_latest_supported_ipsw(void);

// Restores a macOS IPSW to a disk image + platform state files.
// Creates: disk_path, aux_storage_path, hardware_model_path, machine_id_path.
// Progress is reported to stderr. Blocks until complete.
typedef void (*vz_progress_callback)(double fraction);
char *vz_restore_ipsw(
    const char *ipsw_path,
    const char *disk_path,
    uint64_t disk_size_bytes,
    const char *aux_storage_path,
    const char *hardware_model_path,
    const char *machine_id_path,
    vz_progress_callback progress_cb
);

#endif /* VZ_DARWIN_H */
