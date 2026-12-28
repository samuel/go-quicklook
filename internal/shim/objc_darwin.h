#import <AppKit/AppKit.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include "_cgo_export.h"

// takeString converts a string and frees it.
NSString *takeString(char *s);

// GQLMemory releases the memory of a reply when the last object that uses it is deallocated.
@interface GQLMemory : NSObject
@property(readonly) uintptr_t handle;
- (instancetype)initWithHandle:(uintptr_t)handle;
@end

// makeData returns data that uses the memory of a reply.
NSData *makeData(gql_bytes b, GQLMemory *memory);

// makeImage returns a CGImage.
id makeImage(gql_image m, GQLMemory *memory);

// contentTypeOf returns the supported type that the file matches, or else the type of the file.
NSString *contentTypeOf(NSURL *url, NSArray<NSString *> *supportedTypes);
