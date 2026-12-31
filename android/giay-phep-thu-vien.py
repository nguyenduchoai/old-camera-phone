"""In giấy phép của mọi thư viện nằm trong app Host và Remote.

Giấy phép BSD, MIT và Apache buộc kèm nội dung của chúng khi phát app đã dựng.
"""
import glob
import json
import os
import re
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
LICENSE_FILE = re.compile(r"^(licen[sc]e|copying|notice|patents)", re.I)


def go_modules():
    env = dict(os.environ, GOOS="android", GOARCH="arm64", CGO_ENABLED="0")
    out = subprocess.run(["go", "list", "-deps", "-json=Module,Standard", "./mobile"], cwd=os.path.dirname(HERE),
                         env=env, check=True, capture_output=True, text=True).stdout
    decoder, at, found = json.JSONDecoder(), 0, {}
    while at < len(out.rstrip()):
        package, at = decoder.raw_decode(out, at)
        at += len(out[at:]) - len(out[at:].lstrip())
        module = package.get("Module")
        if module and not module.get("Main"):
            module = module.get("Replace") or module
            found[module["Path"]] = (module.get("Version", ""), module["Dir"])
    goroot = subprocess.run(["go", "env", "GOROOT"], check=True, capture_output=True, text=True).stdout.strip()
    if not os.path.exists(os.path.join(goroot, "LICENSE")):
        goroot = os.path.dirname(goroot)  # Homebrew để giấy phép ở thư mục cha
    found["Go"] = ("", goroot)
    return found


def android_libraries():
    names = set()
    for app in ("host", "remote"):
        out = subprocess.run(["./gradlew", "--console=plain", "-q", f":{app}:dependencies", "--configuration", "releaseRuntimeClasspath"],
                             cwd=HERE, check=True, capture_output=True, text=True, stdin=subprocess.DEVNULL).stdout
        for group, name, asked, chosen in re.findall(r"--- ([\w.\-]+):([\w.\-]+)(?::([\w.\-]+))?(?: -> ([\w.\-]+))?", out):
            if chosen or asked:
                names.add((group, name, chosen or asked))
    return sorted(names)


def pom_license(group, name, version):
    cache = os.path.expanduser(os.environ.get("GRADLE_USER_HOME", "~/.gradle"))
    for pom in glob.glob(f"{cache}/caches/modules-2/files-2.1/{group}/{name}/{version}/*/*.pom"):
        text = open(pom, encoding="utf-8").read()
        block = re.search(r"<licenses>(.*?)</licenses>", text, re.S)
        if block:
            return ", ".join(re.findall(r"<name>\s*(.*?)\s*</name>", block[1], re.S))
        parent = re.search(r"<parent>(.*?)</parent>", text, re.S)
        if parent:
            field = lambda tag: re.search(rf"<{tag}>\s*(.*?)\s*</{tag}>", parent[1], re.S)[1]
            return pom_license(field("groupId"), field("artifactId"), field("version"))
    return None


def main():
    missing = []
    print("Giấy phép của các thư viện nằm trong Camera Host và Camera Remote.")
    print("Third-party licenses for the libraries included in Camera Host and Camera Remote.\n")
    print("== Android ==\n")
    for group, name, version in android_libraries():
        found = pom_license(group, name, version)
        if not found:
            missing.append(f"{group}:{name}:{version}")
        print(f"{group}:{name}:{version}  {found}")
    print("person.tflite (EfficientDet-Lite0 int8, Google MediaPipe)  Apache-2.0")
    print("\nThư viện của Qualcomm theo giấy phép riêng của Qualcomm; lời ghi công nằm trong app, tệp assets/qualcomm-notice.txt.")
    print("\n== Go ==")
    apache = None
    for path, (version, folder) in sorted(go_modules().items()):
        files = [f for f in sorted(os.listdir(folder)) if LICENSE_FILE.match(f) and os.path.isfile(os.path.join(folder, f))]
        if not any(not f.lower().startswith(("notice", "patents")) for f in files):
            missing.append(path)
        for f in files:
            text = open(os.path.join(folder, f), encoding="utf-8", errors="replace").read().strip()
            print(f"\n{'-' * 72}\n{path} {version} ({f})\n{'-' * 72}\n{text}")
            if apache is None and "Apache License" in text and "END OF TERMS AND CONDITIONS" in text:
                apache = text
    if apache is None:
        missing.append("nguyên văn Apache-2.0")
    print(f"\n{'-' * 72}\nApache License 2.0, dùng cho các thư viện Android ở trên\n{'-' * 72}\n{apache}")
    if missing:
        sys.exit("Thiếu giấy phép: " + ", ".join(missing))


if __name__ == "__main__":
    main()
