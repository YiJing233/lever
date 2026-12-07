#define NAPI_VERSION 8
#include <node_api.h>
#import <AppKit/AppKit.h>

static NSImage *imageFromPNG(const void *bytes, size_t len, double scaleFactor, NSSize *outSize) {
  if (!bytes || len == 0) {
    return nil;
  }
  NSData *data = [NSData dataWithBytes:bytes length:len];
  NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:data];
  if (!rep || rep.pixelsWide <= 0 || rep.pixelsHigh <= 0) {
    return nil;
  }
  double scale = scaleFactor > 0 ? scaleFactor : 2.0;
  NSSize pointSize = NSMakeSize((CGFloat)rep.pixelsWide / scale, (CGFloat)rep.pixelsHigh / scale);
  rep.size = pointSize;
  NSImage *image = [[NSImage alloc] initWithSize:pointSize];
  [image addRepresentation:rep];
  if (outSize) {
    *outSize = pointSize;
  }
  return image;
}

static BOOL isAppearanceDark(NSAppearance *appearance) {
  if (!appearance) {
    return NO;
  }
  NSAppearanceName match = [appearance bestMatchFromAppearancesWithNames:@[
    NSAppearanceNameAqua,
    NSAppearanceNameDarkAqua,
  ]];
  return [match isEqualToString:NSAppearanceNameDarkAqua];
}

static NSUInteger applyImageInView(NSView *view, NSImage *image) {
  if (!view) {
    return 0;
  }
  NSUInteger updated = 0;
  if ([view isKindOfClass:[NSStatusBarButton class]]) {
    NSStatusBarButton *button = (NSStatusBarButton *)view;
    button.image = image;
    [button setNeedsDisplay:YES];
    updated += 1;
  }
  for (NSView *subview in view.subviews) {
    updated += applyImageInView(subview, image);
  }
  return updated;
}

static napi_value SetAdaptiveTrayImage(napi_env env, napi_callback_info info) {
  size_t argc = 3;
  napi_value argv[3];
  napi_get_cb_info(env, info, &argc, argv, NULL, NULL);

  napi_value result = NULL;
  if (argc < 2) {
    napi_get_boolean(env, false, &result);
    return result;
  }

  bool isLightBuf = false;
  bool isDarkBuf = false;
  napi_is_buffer(env, argv[0], &isLightBuf);
  napi_is_buffer(env, argv[1], &isDarkBuf);
  if (!isLightBuf || !isDarkBuf) {
    napi_get_boolean(env, false, &result);
    return result;
  }

  void *lightBytes = NULL;
  size_t lightLen = 0;
  void *darkBytes = NULL;
  size_t darkLen = 0;
  napi_get_buffer_info(env, argv[0], &lightBytes, &lightLen);
  napi_get_buffer_info(env, argv[1], &darkBytes, &darkLen);

  double scaleFactor = 2.0;
  if (argc >= 3) {
    napi_valuetype valueType = napi_undefined;
    napi_typeof(env, argv[2], &valueType);
    if (valueType == napi_number) {
      double parsed = 2.0;
      if (napi_get_value_double(env, argv[2], &parsed) == napi_ok && parsed > 0) {
        scaleFactor = parsed;
      }
    }
  }

  bool applied = false;
  @autoreleasepool {
    NSSize pointSize = NSZeroSize;
    NSImage *lightImage = imageFromPNG(lightBytes, lightLen, scaleFactor, &pointSize);
    NSImage *darkImage = imageFromPNG(darkBytes, darkLen, scaleFactor, NULL);
    if (lightImage && darkImage && pointSize.width > 0 && pointSize.height > 0) {
      // Draw dynamically per AppKit render pass so colored status dots stay vivid
      // while the monogram ink matches each display's actual menu bar appearance
      // (including dark wallpapers in macOS Light mode, Spaces, and fullscreen).
      NSImage *adaptive = [NSImage imageWithSize:pointSize
                                         flipped:NO
                                  drawingHandler:^BOOL(NSRect dstRect) {
        NSAppearance *appearance = [NSAppearance currentDrawingAppearance];
        NSImage *source = isAppearanceDark(appearance) ? darkImage : lightImage;
        [source drawInRect:dstRect
                  fromRect:NSZeroRect
                 operation:NSCompositingOperationSourceOver
                  fraction:1.0
            respectFlipped:YES
                     hints:nil];
        return YES;
      }];
      adaptive.template = NO;
      adaptive.cacheMode = NSImageCacheNever;

      NSUInteger updated = 0;
      for (NSWindow *window in [NSApp windows]) {
        updated += applyImageInView(window.contentView, adaptive);
      }
      applied = updated > 0;
    }
  }

  napi_get_boolean(env, applied, &result);
  return result;
}

static napi_value Init(napi_env env, napi_value exports) {
  napi_value fn = NULL;
  napi_create_function(
      env, "setAdaptiveTrayImage", NAPI_AUTO_LENGTH, SetAdaptiveTrayImage, NULL, &fn);
  napi_set_named_property(env, exports, "setAdaptiveTrayImage", fn);
  return exports;
}

NAPI_MODULE(NODE_GYP_MODULE_NAME, Init)
