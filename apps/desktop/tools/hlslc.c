#include <windows.h>
#include <d3dcompiler.h>
#include <stdio.h>
#include <stdlib.h>

static char *read_all(const char *path, long *size) {
    FILE *f = fopen(path, "rb");
    if (!f) return NULL;
    fseek(f, 0, SEEK_END);
    *size = ftell(f);
    fseek(f, 0, SEEK_SET);
    char *data = malloc(*size + 1);
    fread(data, 1, *size, f);
    data[*size] = 0;
    fclose(f);
    return data;
}

int main(int argc, char **argv) {
    if (argc != 5) {
        fprintf(stderr, "usage: hlslc <source.hlsl> <entry> <profile> <out.cso>\n");
        return 2;
    }
    long size = 0;
    char *source = read_all(argv[1], &size);
    if (!source) {
        fprintf(stderr, "cannot read %s\n", argv[1]);
        return 1;
    }
    ID3DBlob *code = NULL;
    ID3DBlob *errors = NULL;
    HRESULT hr = D3DCompile(source, size, argv[1], NULL, NULL, argv[2], argv[3], D3DCOMPILE_OPTIMIZATION_LEVEL3, 0, &code, &errors);
    if (errors) {
        fprintf(stderr, "%.*s\n", (int)errors->lpVtbl->GetBufferSize(errors), (const char *)errors->lpVtbl->GetBufferPointer(errors));
    }
    if (FAILED(hr) || !code) {
        fprintf(stderr, "compile failed for %s: 0x%08lx\n", argv[2], (unsigned long)hr);
        return 1;
    }
    FILE *out = fopen(argv[4], "wb");
    if (!out) return 1;
    fwrite(code->lpVtbl->GetBufferPointer(code), 1, code->lpVtbl->GetBufferSize(code), out);
    fclose(out);
    return 0;
}
