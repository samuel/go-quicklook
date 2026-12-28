#include <stddef.h>
#include <stdint.h>

// Memory with a handle belongs to Go and is valid until the handle is passed to gqlRelease. Strings
// are allocated with malloc and freed by the receiver.

typedef struct {
    const void *data;
    size_t len;
} gql_bytes;

typedef struct {
    gql_bytes pix; // data is NULL if there's no image
    int width, height;
    size_t stride;
    int premultiplied;
} gql_image;

typedef struct {
    char *identifier;
    char *content_type;
    gql_bytes data;
} gql_attachment;

typedef struct {
    char *error;    // nothing except the settings is set if this isn't NULL
    char *settings; // from gqlOpen, a JSON array of the settings that made a difference
    uintptr_t handle;
    char *title;
    gql_image image;
    char *path;
    char *content_type;
    gql_bytes data;
    int width, height;
    gql_attachment *attachments; // allocated with malloc
    int attachment_count;
} gql_reply;

// gqlExtensionInfo returns the extension point and content types separated by newlines, or NULL if
// the process isn't an extension.
char *gqlExtensionInfo(void);
// gqlAppID returns the bundle identifier of the app, or an empty string if the process isn't an app.
char *gqlAppID(void);
// gqlShowApp shows the app's windows. The types that gqlOpen supports are separated by newlines.
void gqlShowApp(const char *types);
// gqlFileType returns the uniform type identifier of a file, or an error message in *error.
char *gqlFileType(const char *path, char **error);
// gqlTypeInfo returns a JSON object that describes a uniform type identifier, or NULL if macOS doesn't know it.
char *gqlTypeInfo(const char *identifier);
char *gqlTempDir(void);
// gqlSRGBProfile returns an ICC profile. The data is allocated with malloc.
gql_bytes gqlSRGBProfile(void);
int gqlRun(void);
void gqlLog(const char *message, size_t len);
