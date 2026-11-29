# The deploy rule, written shorter, with the role check: after the freeze
# and the admin tests, only an engineer may deploy in working hours.

def run(x):
    if x["freeze"]:
        return False
    if x["role"] == "admin":
        return True
    if x["role"] != "engineer":
        return False
    weekday = x["day"] in ("Mon", "Tue", "Wed", "Thu", "Fri")
    return weekday and x["time"] >= "09:00" and x["time"] < "17:00"
